import i18n from 'i18next';

/** The moment of a record, to the second and with the year, as the audit trail writes it. */
export const stamp = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language || undefined, {
    day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit',
}) : '–');
