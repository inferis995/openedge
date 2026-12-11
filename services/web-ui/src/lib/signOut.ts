import { useAuthStore } from '@/stores/useAuthStore';
import { disablePush, unsubscribeOnLogout } from '@/pwa/push';
import { ssoApi } from '@/api/sso';
import { clearSSOSession, isSSOSession } from '@/lib/ssoBootstrap';

/**
 * Signs out from the menu: when the user chose so on this device, its push
 * notifications stop first (while the session can still tell the server),
 * then the session ends. A failure to reach the server never keeps the user
 * signed in.
 */
export async function signOut(): Promise<void> {
    if (unsubscribeOnLogout()) {
        try {
            await Promise.race([disablePush(), new Promise((r) => setTimeout(r, 4000))]);
        } catch {
            // Offline: the subscription stays on the server until a push to it fails.
        }
    }
    // A session opened by single sign-on also ends at the identity provider
    // (RP-initiated logout), when it offers that: asked while the session
    // can still ask, followed once it is over.
    let providerLogout = '';
    if (isSSOSession()) {
        providerLogout = await Promise.race([ssoApi.logoutUrl(), new Promise<string>((r) => setTimeout(() => r(''), 3000))]);
    }
    clearSSOSession();
    useAuthStore.getState().logout();
    if (providerLogout) window.location.assign(providerLogout);
}
