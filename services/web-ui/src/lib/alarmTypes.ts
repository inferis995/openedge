import i18n from '@/i18n';

// Descrizione unica delle condizioni di allarme, condivisa fra la scheda di
// configurazione del tag e la pagina degli allarmi. Stava dentro TagAlarmsTab:
// da quando esistono condizioni senza soglia serve anche altrove, e due copie
// dello stesso elenco divergono al primo tipo aggiunto.

export interface AlarmTypeMeta {
    label: string;
    thresholdLabel: string;
    helper: string;
}

// Read through getters so the text follows the language the user picks: the
// components that show it re-render on a language change and read it again.
// The strings live in locales/<lang>/alarm-types.json.
function meta(type: string, withThreshold: boolean): AlarmTypeMeta {
    return {
        get label() { return i18n.t(`alarmTypes.${type}.label`); },
        get thresholdLabel() { return withThreshold ? i18n.t(`alarmTypes.${type}.threshold`) : ''; },
        get helper() { return i18n.t(`alarmTypes.${type}.helper`); },
    };
}

export const ALARM_TYPE_LABELS: Record<string, AlarmTypeMeta> = {
    bool_true:  meta('bool_true', false),
    bool_false: meta('bool_false', false),
    high:       meta('high', true),
    low:        meta('low', true),
    high_high:  meta('high_high', true),
    low_low:    meta('low_low', true),
    // Condizioni di "salute": non guardano il valore ma il collegamento.
    // Non hanno soglia — il ritardo È la loro soglia (quanti secondi di
    // silenzio, o di immobilità, si tollerano prima di allarmare).
    comm_loss:  meta('comm_loss', false),
    frozen:     meta('frozen', false),
};

// Condizioni che non hanno una soglia numerica: booleane e di salute.
export const NO_THRESHOLD_TYPES = new Set(['bool_true', 'bool_false', 'comm_loss', 'frozen']);

// Condizioni di salute: il "ritardo" è il timeout di silenzio/immobilità,
// non un anti-rimbalzo, e va spiegato diversamente all'operatore.
export const HEALTH_TYPES = new Set(['comm_loss', 'frozen']);

// Short name for lists and details: every condition the server writes has one,
// the kinds a tag's alarms can have and those raised by rules, diagnostics,
// plant systems and drivers. The CSV export keeps the raw value, which is what
// a program reads back. A kind nobody listed is shown as words, not as a code.
export function alarmTypeBadgeLabel(alarmType: string): string {
    const type = alarmType.toLowerCase();
    const known = i18n.t(`alarmTypes.${type}.badge`, { defaultValue: '' }) || i18n.t(`alarmTypes.${type}.label`, { defaultValue: '' });
    if (known) return known;
    const words = type.replace(/_/g, ' ');
    return words.charAt(0).toUpperCase() + words.slice(1);
}
