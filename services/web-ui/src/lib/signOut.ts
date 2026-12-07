import { useAuthStore } from '@/stores/useAuthStore';
import { disablePush, unsubscribeOnLogout } from '@/pwa/push';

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
    useAuthStore.getState().logout();
}
