import { useId, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { isValidTimeZone, timeZoneNames } from '@/components/settings/timezones';

/**
 * An IANA time zone, typed or picked from the browser's list. Empty means
 * "not set": the fallback (the organization's for a site, the server's for
 * the organization) applies, and the field says which.
 */
export function TimezoneField({ id, value, onChange, fallback, invalidMessage }: {
    id: string;
    value: string;
    onChange: (v: string) => void;
    /** What applies when empty, in words ("come il server", "Europe/Rome dell'organizzazione"). */
    fallback: string;
    invalidMessage?: string;
}) {
    const { t, i18n } = useTranslation();
    const listId = useId();
    const names = useMemo(() => timeZoneNames(), []);
    const trimmed = value.trim();
    const invalid = trimmed !== '' && !isValidTimeZone(trimmed);
    let now = '';
    if (trimmed !== '' && !invalid) {
        now = new Date().toLocaleString(i18n.language, { timeZone: trimmed, weekday: 'short', hour: '2-digit', minute: '2-digit', timeZoneName: 'shortOffset' });
    }
    return (
        <div className="space-y-1.5">
            <Input id={id} list={listId} value={value} onChange={(e) => onChange(e.target.value)}
                placeholder={t('settingsUx.tz.placeholder')} spellCheck={false} autoComplete="off"
                className="max-w-sm" aria-invalid={invalid} aria-describedby={`${id}-tz-note`} />
            <datalist id={listId}>
                {names.map((n) => <option key={n} value={n} />)}
            </datalist>
            <p id={`${id}-tz-note`} className={invalid ? 'text-xs font-medium text-status-critical' : 'text-xs text-muted-foreground'} role={invalid ? 'alert' : undefined}>
                {invalid
                    ? (invalidMessage ?? t('settingsUx.tz.invalid'))
                    : trimmed === '' ? t('settingsUx.tz.unset', { fallback }) : t('settingsUx.tz.now', { time: now })}
            </p>
        </div>
    );
}
