import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router-dom'
import './index.css'
import { i18nReady } from './i18n'
import App from './App.tsx'
import { ErrorBoundary } from './components/ErrorBoundary.tsx'
import { askAgain } from './lib/connection'
import { consumeSSOToken } from './lib/ssoBootstrap'
import { registerServiceWorker } from './pwa/register'

// Must run BEFORE the router mounts: the SSO callback hands the JWT back in the
// URL fragment, and RequireAuth's redirect to /login would otherwise discard it.
consumeSSOToken()

// The installable app (docs/modules/MOBILE.md): offline app shell, push
// notifications, updates the user accepts. Production builds only.
registerServiceWorker()

const queryClient = new QueryClient({
    defaultOptions: {
        queries: {
            staleTime: 5000,
            refetchOnWindowFocus: false,
            retry: askAgain,
        },
    },
})

const rootEl = document.getElementById('root');
if (!rootEl) throw new Error('missing #root element');
// The strings of the interface are a file of their own (src/i18n). Without them,
// the page is still better than a blank one.
void i18nReady.finally(() => {
    createRoot(rootEl).render(
        <StrictMode>
            <ErrorBoundary>
                <QueryClientProvider client={queryClient}>
                    <BrowserRouter>
                        <App />
                    </BrowserRouter>
                </QueryClientProvider>
            </ErrorBoundary>
        </StrictMode>,
    );
});
