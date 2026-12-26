// Colour arithmetic for the one colour the app does not choose: the one an
// organization picks for itself.

/** Hue 0–360, saturation and lightness 0–100. */
export type HSL = [number, number, number];

function channels(hex: string): [number, number, number] | null {
    let h = hex.trim().replace('#', '');
    if (h.length === 3) h = h.split('').map((c) => c + c).join('');
    if (!/^[0-9a-fA-F]{6}$/.test(h)) return null;
    return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255) as [number, number, number];
}

export function hexToHsl(hex: string): HSL | null {
    const rgb = channels(hex);
    if (!rgb) return null;
    const [r, g, b] = rgb;
    const max = Math.max(r, g, b);
    const min = Math.min(r, g, b);
    const l = (max + min) / 2;
    if (max === min) return [0, 0, l * 100];
    const d = max - min;
    const s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    const h = max === r ? (g - b) / d + (g < b ? 6 : 0) : max === g ? (b - r) / d + 2 : (r - g) / d + 4;
    return [Math.round(h * 60), Math.round(s * 100), Math.round(l * 100)];
}

/** WCAG relative luminance, 0 (black) to 1 (white). */
export function luminance([h, s, l]: HSL): number {
    const a = (s / 100) * Math.min(l / 100, 1 - l / 100);
    const f = (n: number) => {
        const k = (n + h / 30) % 12;
        const c = l / 100 - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
        return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
    };
    return 0.2126 * f(0) + 0.7152 * f(8) + 0.0722 * f(4);
}

/** WCAG contrast ratio, 1 to 21. */
export function contrast(a: HSL, b: HSL): number {
    const [x, y] = [luminance(a), luminance(b)].sort((m, n) => n - m);
    return (x + 0.05) / (y + 0.05);
}

/**
 * The same hue, as light or as dark as it takes to be read as text on `bg`
 * (4.5:1, WCAG AA). A colour that already reads is returned as it is.
 */
export function readableOn(color: HSL, bg: HSL, ratio = 4.5): HSL {
    const step = luminance(bg) > 0.18 ? -2 : 2;
    let l = color[2];
    const at = (): HSL => [color[0], color[1], l];
    while (contrast(at(), bg) < ratio && l !== (step < 0 ? 0 : 100)) l = Math.min(100, Math.max(0, l + step));
    return at();
}

export const hslToken = ([h, s, l]: HSL) => `${h} ${s}% ${Math.round(l)}%`;
