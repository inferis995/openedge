import { useMemo, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEETagTestResult } from '@/api/dashboard';
import { AlertTriangle } from '@/components/icons';
import { TagOptions } from '@/components/tags/TagOptions';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { formatApiError } from '@/lib/api-error-handler';
import { formatNumber, formatPercent, onClock } from '@/lib/oee';
import { isBlocking, tagsFor, type TagRole } from '@/lib/oeeProfile';
import type { TagWithHierarchy } from '@/types/trend';

/** One of the tags of a line: which one it is, and what it did in the last days. */
export function TagField({ id, label, hint, role, tags, value, onChange, likely, band, children }: {
    id: string;
    label: string;
    hint: string;
    role: TagRole;
    tags: TagWithHierarchy[];
    value: number | null;
    onChange: (id: number | null) => void;
    /** One that by its name could be it: offered, not chosen. */
    likely?: TagWithHierarchy;
    /** Of a running tag: the values that mean the line runs. */
    band?: { from: number | null; to: number | null };
    /** What else has to be said about the tag, once it is chosen. */
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const list = useMemo(() => tagsFor(tags, role), [tags, role]);
    return (
        <Field label={label} htmlFor={id} hint={value === null ? hint : undefined}>
            <NativeSelect id={id} className="w-full" value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
                <option value="">{t('oeeProfiles.no_tag')}</option>
                {value !== null && !list.some((x) => x.id === value) && <option value={value}>{t('oeeProfiles.tag_n', { id: value })}</option>}
                <TagOptions tags={list} />
            </NativeSelect>
            {value === null && likely && (
                <div className="flex flex-wrap items-center gap-2 text-sm">
                    <span>{t('oeeProfiles.maybe', { tag: likely.alias || likely.code })}</span>
                    <Button type="button" variant="outline" size="sm" onClick={() => onChange(likely.id)}>{t('oeeProfiles.use_it')}</Button>
                </div>
            )}
            {value !== null && children}
            {value !== null && <TagCheck tagId={value} role={role} band={band} />}
        </Field>
    );
}

/** What the chosen tag did in the last seven days, so that a wrong one is seen before the figures are. */
function TagCheck({ tagId, role, band }: { tagId: number; role: TagRole; band?: { from: number | null; to: number | null } }) {
    const { t } = useTranslation();
    const { data, isPending, error } = useQuery({
        queryKey: ['oee-test-tag', tagId, role, band?.from ?? null, band?.to ?? null],
        queryFn: ({ signal }) => oeeApi.testTag(tagId, role, band, signal),
        staleTime: 60_000,
    });
    return (
        <div aria-live="polite" className="text-xs text-muted-foreground">
            {isPending ? t('oeeProfiles.checking')
                : error ? t('oeeProfiles.check_failed', { why: formatApiError(error).message })
                    : data && <Verdict r={data} role={role} />}
        </div>
    );
}

function Verdict({ r, role }: { r: OEETagTestResult; role: TagRole }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const amount = (v: number) => [formatNumber(v, Number.isInteger(v) ? 0 : 1, lang), r.unit].filter(Boolean).join(' ');
    const mine = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const facts = [
        r.run_percent != null && t('oeeProfiles.ran_for', { value: formatPercent(r.run_percent, 0, lang) }),
        role === 'counter' && r.increase != null && t('oeeProfiles.went_up', { value: amount(r.increase) }),
        r.coverage !== null && r.coverage < 95 && t('oee.remark_coverage', { value: formatPercent(r.coverage, 0, lang) }),
    ].filter(Boolean);
    return (
        <div className="space-y-0.5">
            {r.warnings.map((w) => (
                <p key={w} className={isBlocking(w) ? 'flex items-start gap-1.5 font-medium text-status-warning' : undefined}>
                    {isBlocking(w) && <AlertTriangle size={16} className="shrink-0" aria-hidden />}
                    {t(`oeeProfiles.warn_${w}`)}
                </p>
            ))}
            {facts.length > 0 && <p>{t('oeeProfiles.last_days')} {facts.join(', ')}.</p>}
            {r.current_at && (
                <p>
                    {r.current_value === null
                        ? t('oeeProfiles.last_bad', { when: onClock(r.current_at, mine, lang, { dateStyle: 'short', timeStyle: 'short' }) })
                        : t('oeeProfiles.last_value', { value: amount(r.current_value), when: onClock(r.current_at, mine, lang, { dateStyle: 'short', timeStyle: 'short' }) })}
                </p>
            )}
        </div>
    );
}
