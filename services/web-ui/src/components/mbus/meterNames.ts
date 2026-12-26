import type { TFunction } from 'i18next';
import type { MbusRecord } from '@/api/mbus';

// The meter's words in the language in use: the driver writes the names of
// the EN 13757 tables in English. One it adds later is shown as it comes.

/** What the meter measures: "calore, mandata". */
export const mediumName = (name: string, t: TFunction): string =>
  name ? t(`mbus.medium.${name.toLowerCase().replace(/[^a-z]+/g, '_').replace(/^_|_$/g, '')}`, { defaultValue: name }) : '';

/** A record: its quantity, and which value of it when it is not the current one. */
export function recordName(r: MbusRecord, t: TFunction): { name: string; which: string } {
  return {
    name: t(`mbus.quantity.${r.quantity}`, { defaultValue: r.description }),
    which: [
      r.function !== 'instantaneous' && t(`mbus.function.${r.function}`, { defaultValue: r.function }),
      r.storage > 0 && t('mbus.storage', { n: r.storage }),
      r.tariff > 0 && t('mbus.tariff', { n: r.tariff }),
    ].filter(Boolean).join(', '),
  };
}
