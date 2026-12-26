/**
 * Puts a text on the clipboard. The browser's clipboard needs https, and a
 * plant often reaches its server on plain http: there the old way still works.
 */
export async function copyText(text: string): Promise<boolean> {
    try {
        if (navigator.clipboard) {
            await navigator.clipboard.writeText(text);
            return true;
        }
    } catch { /* refused: the other way */ }
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.cssText = 'position:fixed;top:0;opacity:0';
    // Inside an open dialog the focus cannot leave it.
    (document.querySelector('[role=dialog]') ?? document.body).append(area);
    const focused = document.activeElement as HTMLElement | null;
    area.select();
    try {
        return document.execCommand('copy');
    } catch {
        return false;
    } finally {
        area.remove();
        focused?.focus();
    }
}
