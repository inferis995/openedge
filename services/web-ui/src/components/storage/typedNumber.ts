import { formatLocale } from '@/lib/historyFormat';

/** A number as it stands in a field: the decimal sign of the language, and no thousands. */
export const typedNumber = (n: number, lang: string) =>
    n.toLocaleString(formatLocale(lang), { useGrouping: false, maximumFractionDigits: 10 });
