// The colours of a plant drawing. A drawing has a background of its own, which
// the person who made it chose: what is drawn on it takes its light or its dark
// colours from that background, not from the theme of the app around it.

/** The background of a new drawing: the grey of a control room screen. */
export const PLANT_BACKGROUND = '#D9DEDD';

/** The tokens of index.css, as a colour for SVG attributes and styles. */
export const PLANT = {
    body: 'hsl(var(--plant-body))',
    line: 'hsl(var(--plant-line))',
    idle: 'hsl(var(--plant-idle))',
    level: 'hsl(var(--plant-level))',
    pipe: 'hsl(var(--plant-pipe))',
    text: 'hsl(var(--foreground))',
    muted: 'hsl(var(--muted-foreground))',
    running: 'hsl(var(--signal-good))',
    warning: 'hsl(var(--signal-warning))',
    alarm: 'hsl(var(--signal-critical))',
    /** As text: the lamp colours are too light to be read. */
    warningText: 'hsl(var(--status-warning))',
    alarmText: 'hsl(var(--status-critical))',
    /** Supply and return, hot and cold: pipes, coils and ducts. */
    hot: '#B5574A',
    cold: '#3E7CB1',
    extract: '#B08A3E',
} as const;

/** What a colour field shows while the drawing uses the colours above: such a
 *  field takes only #rrggbb. */
export const PLANT_HEX = {
    running: '#278F5B', idle: '#8F9B9F', level: '#5C95BC', pipe: '#85949A', text: '#1B2428', plate: '#FFFFFF', flow: '#FFFFFF', cold: '#3E7CB1',
} as const;

/** The colour a widget has while none was picked for it. */
export function defaultColor(type: string): string {
    switch (type) {
        case 'value': case 'label': case 'clock': return PLANT_HEX.text;
        case 'gauge': case 'tank': case 'silo': case 'bargraph': return PLANT_HEX.level;
        case 'pipe': return PLANT_HEX.pipe;
        default: return PLANT_HEX.running;
    }
}

/** Whether what lies on this background must be light. */
export function isDarkBackground(background: string | undefined | null): boolean {
    const m = /^#([0-9a-f]{3}|[0-9a-f]{6,8})$/i.exec((background ?? '').trim());
    if (!m) return false;
    const hex = m[1].length === 3 ? [...m[1]].map((c) => c + c).join('') : m[1];
    const [r, g, b] = [0, 2, 4].map((i) => {
        const c = parseInt(hex.slice(i, i + 2), 16) / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b < 0.2;
}

/** The class of the element that carries a drawing's background. */
export const plantScreen = (background: string | undefined | null): string =>
    `plant-screen ${isDarkBackground(background) ? 'dark' : 'light'}`;
