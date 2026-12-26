/**
 * Coordinate parsing per la mappa GIS.
 *
 * Il campo lat/lon deve accettare ciò che un operatore incolla: «39,3592»
 * (virgola decimale italiana), «39.3592, 16.5142» (coppia Google Maps),
 * «-33.8, 151.2» (il meno per sud e ovest), «40°30'12"N 16°30'0"E»
 * (gradi-minuti-secondi) o «N 39.3 E 16.5».
 * La funzione ritorna null invece di lanzare: un input sbagliato non deve
 * rompere la pagina, solo non aggiornare il campo.
 */

export interface ParsedCoords {
    latitude: number;
    longitude: number;
}

const NUMBER = String.raw`\d+(?:[.,]\d+)?`;
/** Degrees, with minutes and seconds if there are any, also with spaces between; the minus in front is of the whole. */
const DEGREES = String.raw`(-?)\s*(${NUMBER})\s*[°º]?(?:\s*(${NUMBER})\s*['′])?(?:\s*(${NUMBER})\s*(?:"|″|''|”))?`;
const SEPARATOR = String.raw`(?:\s*[;,]\s*|\s+|(?=[NSEWO]))`;
/** The letter of the hemisphere is before both values, or after. */
const BEFORE = new RegExp(String.raw`^([NSEWO])\s*${DEGREES}${SEPARATOR}([NSEWO])\s*${DEGREES}$`, 'i');
const AFTER = new RegExp(String.raw`^${DEGREES}\s*([NSEWO])?${SEPARATOR}${DEGREES}\s*([NSEWO])?$`, 'i');

function degrees([sign, ...parts]: (string | undefined)[], hemisphere = ''): number {
    const [deg, min, sec] = parts.map((p) => parseFloat((p ?? '0').replace(',', '.')));
    // The sign is of the whole sum: -3° 42' is -3.7. Where there is a letter, the letter decides.
    const value = deg + min / 60 + sec / 3600;
    return (hemisphere ? /[SOW]/i.test(hemisphere) : !!sign) ? -value : value;
}

/**
 * Parser tollerante di una coppia di coordinate.
 * Accetta separatore virgola, punto e virgola o spazio; gradi decimali o DMS;
 * emisferi N/S/E/W (e O per Ovest, uso italiano). Ritorna null se non riconosce
 * due valori plausibili: un numero solo è una latitudine senza longitudine.
 */
export function parseCoords(input: string): ParsedCoords | null {
    // A mark or a letter divides without a space too: 40°30'0"N16°30'0"E.
    const text = input.replace(/[NSEWO°'"″”](?=[-\d])/gi, '$& ').replace(/\s+/g, ' ').trim();
    const before = text.match(BEFORE), after = before ? null : text.match(AFTER);
    let first: [value: number, hemisphere?: string], second: typeof first;
    if (before) {
        first = [degrees(before.slice(2, 6), before[1]), before[1]];
        second = [degrees(before.slice(7, 11), before[6]), before[6]];
    } else if (after) {
        first = [degrees(after.slice(1, 5), after[5]), after[5]];
        second = [degrees(after.slice(6, 10), after[10]), after[10]];
    } else return null;
    // "E 16.5 N 39.3": the letters say which of the two is the latitude.
    const east = (c: typeof first) => /[EWO]/i.test(c[1] ?? ''), north = (c: typeof first) => /[NS]/i.test(c[1] ?? '');
    if (east(first) && north(second)) [first, second] = [second, first];
    if (east(first) || north(second)) return null;
    const latitude = first[0], longitude = second[0];
    // Not a place on Earth: the two are swapped, or something else was pasted.
    if (Math.abs(latitude) > 90 || Math.abs(longitude) > 180) return null;
    return { latitude, longitude };
}

/** Formatta una coordinata per la casella di testo: gradi decimali, 6 cifre. */
export function formatCoord(v: number | null | undefined): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return '';
    return v.toFixed(6);
}

/** Risultato di una ricerca luogo su Nominatim. */
export interface PlaceResult {
    displayName: string;
    latitude: number;
    longitude: number;
}

/**
 * Ricerca luogo su Nominatim (OpenStreetMap), gratuito e senza API key.
 * Il header From identifica l'app, come chiede la usage policy di Nominatim.
 */
export async function searchPlace(query: string, signal?: AbortSignal): Promise<PlaceResult[]> {
    const url = `https://nominatim.openstreetmap.org/search?format=json&limit=5&q=${encodeURIComponent(query)}`;
    const res = await fetch(url, {
        signal,
        headers: { Accept: 'application/json', From: 'openedge-web-ui' },
    });
    if (!res.ok) throw new Error(`nominatim ${res.status}`);
    const rows: { display_name: string; lat: string; lon: string }[] = await res.json();
    return rows.map((r) => ({
        displayName: r.display_name,
        latitude: parseFloat(r.lat),
        longitude: parseFloat(r.lon),
    }));
}
