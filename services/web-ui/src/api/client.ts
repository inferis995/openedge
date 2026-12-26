import axios, { AxiosError, InternalAxiosRequestConfig } from 'axios';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import i18n from '@/i18n';
import { isPlantScopeRefusal, usePlantScopeStore } from '@/stores/usePlantScopeStore';
import { requestSignature, withSignature, RETRY_CODES, type SignatureRequirement } from '@/lib/signature';
import { markNotSigned, refusalMessage } from '@/lib/api-error-handler';

// Extend InternalAxiosRequestConfig to include metadata
interface CustomAxiosRequestConfig extends InternalAxiosRequestConfig {
    metadata?: {
        startTime: number;
    };
}

declare module 'axios' {
    interface AxiosRequestConfig {
        /** Asked by the frame of every page, not by the page: a refusal of
         *  the account's limits says nothing about what the page shows. */
        ofTheFrame?: boolean;
    }
}

// Create API client with base URL
const api = axios.create({
    baseURL: '/api', // Proxy in nginx will redirect to backend
    headers: {
        'Content-Type': 'application/json',
    },
    timeout: 10000,
});

// Endpoints that require organization context
const ORG_REQUIRED_ENDPOINTS = [
    '/sites', '/areas', '/gateways', '/tags', '/history', '/audit',
    '/config/import', '/config/export', '/oee'
];

// Request interceptor to add X-Organization-ID header
api.interceptors.request.use(
    (config: CustomAxiosRequestConfig) => {
        const { selectedOrgId } = useNavigationStore.getState();
        const { token } = useAuthStore.getState();

        if (token) {
            config.headers['Authorization'] = `Bearer ${token}`;
        }

        // Check if this endpoint requires organization context
        const url = config.url || '';
        const requiresOrg = ORG_REQUIRED_ENDPOINTS.some(ep => url.startsWith(ep));

        // A call that names its organization keeps it (an assessor working
        // in an organization it is assigned to, docs/modules/ASSESSMENT.md).
        if (config.headers['X-Organization-ID']) {
            // as given
        } else if (selectedOrgId) {
            config.headers['X-Organization-ID'] = selectedOrgId.toString();
        } else if (requiresOrg) {
            // Log warning for endpoints that require org context
            console.warn(`[API] Warning: Organization ID not set for ${url}. This request may fail with 403.`);
        }
        // A file takes as long as it takes to make and to download: whoever
        // asked for it can stop it, a clock of ten seconds must not.
        if (config.responseType === 'blob' && config.timeout === api.defaults.timeout) {
            config.timeout = 0;
        }
        // Add request metadata for loading states
        config.metadata = { startTime: Date.now() };
        return config;
    },
    (error) => {
        console.error('Request error:', error);
        return Promise.reject(error);
    }
);

// Response interceptor for generic error handling
api.interceptors.response.use(
    (response) => {
        // Log slow requests
        const config = response.config as CustomAxiosRequestConfig;
        const duration = Date.now() - (config.metadata?.startTime || 0);
        if (duration > 3000) {
            console.warn(`Slow API request: ${response.config.url} took ${duration}ms`);
        }
        return response;
    },
    async (error: AxiosError) => {
        // The refusal of a file is JSON inside a blob: read here, so that
        // everything after sees why, a signature asked for included.
        if (error.response?.data instanceof Blob && error.response.data.type.includes('json')) {
            try {
                error.response.data = JSON.parse(await error.response.data.text());
            } catch { /* cut on the way: the status says what there is to say */ }
        }

        // An action that needs an electronic signature (Compliance pack):
        // ask the person, then send the same request again, signed. A
        // signature refused for a reason they can correct asks again.
        const data = error.response?.data as ({ code?: string; error?: string } & Partial<SignatureRequirement>) | undefined;
        const original = error.config as (CustomAxiosRequestConfig & { signatureRequirement?: SignatureRequirement; signatureTries?: number }) | undefined;
        if (original && error.response?.status === 428 && data?.code === 'signature_required') {
            original.signatureRequirement = data as SignatureRequirement;
            original.signatureTries = 0;
            const input = await requestSignature(original.signatureRequirement);
            if (input) {
                return api.request({ ...original, data: withSignature(original.data, input) });
            }
            markNotSigned(error);
            return Promise.reject(error);
        } else if (original?.signatureRequirement && data?.code && RETRY_CODES.has(data.code) && (original.signatureTries ?? 0) < 5) {
            original.signatureTries = (original.signatureTries ?? 0) + 1;
            const req = { ...original.signatureRequirement, mfa: original.signatureRequirement.mfa || data.code === 'signature_mfa_required' };
            const input = await requestSignature(req, refusalMessage(data, error.response?.status ?? 0));
            if (input) {
                return api.request({ ...original, data: withSignature(original.data, input) });
            }
            markNotSigned(error);
            return Promise.reject(error);
        }

        // Asked for by a view that is gone, or has asked something else since.
        if (axios.isCancel(error)) return Promise.reject(error);

        // Enhanced error logging with context
        const requestInfo = {
            url: error.config?.url,
            method: error.config?.method?.toUpperCase(),
            status: error.response?.status,
            statusText: error.response?.statusText,
        };

        // Log detailed error information
        console.error('API Error:', {
            ...requestInfo,
            message: error.response?.data || error.message,
            code: error.code,
        });

        // Handle specific error cases
        if (error.response?.status === 403 &&
            (error.response.data as { code?: string } | undefined)?.code === 'password_change_required') {
            // The account still has the default password; RequireAuth shows
            // the change-password screen instead of the page.
            useAuthStore.getState().requirePasswordChange();
        } else if (isPlantScopeRefusal(error.response?.data)) {
            // Not a fault. The person reads it in their language, wherever
            // the page shows what the server said.
            const refusal = error.response.data;
            refusal.error = i18n.t(refusal.whole_organization ? 'plantScope.whole' : 'plantScope.outside');
            if (error.config?.method === 'get' && !error.config.ofTheFrame) {
                usePlantScopeStore.getState().leftOut(window.location.pathname);
            }
        } else if (error.response?.status === 403) {
            console.error('403 Forbidden - Organization access denied. Check X-Organization-ID header.');
        } else if (error.response?.status === 401) {
            console.error('401 Unauthorized - Authentication required');
            // Auto logout
            useAuthStore.getState().logout();
            // Redirect to login is handled by React Router (RequireAuth)
        } else if (error.code === 'ECONNABORTED') {
            console.error('Request timeout - Server took too long to respond');
        } else if (error.code === 'ERR_NETWORK') {
            console.error('Network error - Unable to reach server');
        }

        return Promise.reject(error);
    }
);

export default api;
