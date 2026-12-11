import api from './client';

// Single sign-on over OpenID Connect: an organization's identity provider
// (docs/modules/SSO.md). The client secret is write-only: the API says only
// whether one is stored.

export type SSORole = 'admin' | 'assessor' | 'user';

export interface SSORoleMapping {
    group: string;
    role: SSORole;
}

export interface SSOConfig {
    org_id: number;
    enabled: boolean;
    slug: string;
    issuer_url: string;
    client_id: string;
    scopes: string[];
    allowed_domains: string[];
    email_claim: string;
    name_claim: string;
    username_claim: string;
    groups_claim: string;
    role_mappings: SSORoleMapping[];
    /** '' refuses users in none of the mapped groups. */
    default_role: SSORole | '';
    auto_provision: boolean;
    sso_required: boolean;
    require_verified_email: boolean;
    callback_name: string;
    has_client_secret: boolean;
    updated_at?: string;
    updated_by?: string;
}

export interface SSOConfigResponse {
    configured: boolean;
    config: SSOConfig;
    redirect_uri: string;
    encryption_key_configured: boolean;
}

/** What is saved: the configuration plus, optionally, a new secret. */
export type SSOConfigInput = Omit<SSOConfig, 'org_id' | 'has_client_secret' | 'updated_at' | 'updated_by'> & {
    client_secret?: string;
};

export interface SSODiscovery {
    issuer: string;
    authorization_endpoint: string;
    token_endpoint: string;
    userinfo_endpoint?: string;
    jwks_uri: string;
    end_session_endpoint?: string;
    pkce_s256: boolean;
}

export interface SSOTestResult {
    ok: boolean;
    discovery?: SSODiscovery;
    warnings?: string[];
    error?: string;
}

export const ssoApi = {
    get: async (orgId: number): Promise<SSOConfigResponse> =>
        (await api.get(`/organizations/${orgId}/sso`)).data,
    save: async (orgId: number, cfg: SSOConfigInput): Promise<SSOConfigResponse> =>
        (await api.put(`/organizations/${orgId}/sso`, cfg)).data,
    remove: async (orgId: number): Promise<void> => {
        await api.delete(`/organizations/${orgId}/sso`);
    },
    test: async (orgId: number, cfg: SSOConfigInput): Promise<SSOTestResult> =>
        (await api.post(`/organizations/${orgId}/sso/test`, cfg, { validateStatus: s => s === 200 || s === 502 })).data,
    /** The identity provider's logout for the signed-in user ('' when none). */
    logoutUrl: async (): Promise<string> => {
        try {
            return (await api.get('/auth/sso-logout')).data?.url ?? '';
        } catch {
            return '';
        }
    },
};

/** Where the browser starts a sign-in: an e-mail address or the organization's code. */
export function ssoLoginUrl(who: string): string {
    const v = who.trim();
    const param = v.includes('@') ? 'email' : 'org';
    return `/api/auth/sso/oidc/login?${param}=${encodeURIComponent(v)}`;
}
