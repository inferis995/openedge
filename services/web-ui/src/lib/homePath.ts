/**
 * The home page for this screen: the mobile home (/m) on a phone or in the
 * installed app, the dashboard elsewhere.
 */
export function homePath(): string {
    if (typeof window === 'undefined' || !window.matchMedia) return '/';
    const phone = window.matchMedia('(max-width: 767px)').matches;
    const installed = window.matchMedia('(display-mode: standalone)').matches;
    return phone || installed ? '/m' : '/';
}
