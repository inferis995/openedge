import type { TFunction } from 'i18next';

const NAMED = ['flat', 'peak', 'offpeak'];

/** A price band as people read it: F1, F2 and F3 are already names, the others are ids. */
export const bandName = (t: TFunction, band: string) => (NAMED.includes(band) ? t(`tb.band_${band}`) : band);
