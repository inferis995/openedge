import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router-dom'
import './index.css'
import './i18n'
import App from './App.tsx'
import { ErrorBoundary } from './components/ErrorBoundary.tsx'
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
        },
    },
})

const rootEl = document.getElementById('root');
if (!rootEl) throw new Error('missing #root element');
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
)
