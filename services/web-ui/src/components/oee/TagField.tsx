import { useMemo, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEETagTestResult } from '@/api/dashboard';
import { AlertTriangle, Loader2 } from '@/components/icons';
import { TagOptions } from '@/components/tags/TagOptions';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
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
    /** What goes with the tag: its rate, the values it runs at, what is done without it. */
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const list = useMemo(() => tagsFor(tags, role), [tags, role]);
    return (
        <div className="grid gap-x-8 gap-y-2 py-3 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <div className="space-y-0.5">
                <Label htmlFor={id}>{label}</Label>
                <p id={`${id}-hint`} className="text-xs text-muted-foreground">{hint}</p>
            </div>
            <div className="min-w-0 space-y-2">
                <NativeSelect id={id} className="w-full" aria-describedby={`${id}-hint`} value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
                    <option value="">{t('oeeProfiles.no_tag')}</option>
                    {value !== null && !list.some((x) => x.id === value) && <option value={value}>{t('oeeProfiles.tag_n', { id: value })}</option>}
                    <TagOptions tags={list} />
                </NativeSelect>
                {/* The offer goes once it is taken, and the focus is where the answer is. */}
                {value === null && likely && (
                    <div className="flex flex-wrap items-center gap-2 text-sm">
                        <span>{t('oeeProfiles.maybe', { tag: likely.alias || likely.code })}</span>
                        <Button type="button" variant="outline" size="sm" onClick={() => { document.getElementById(id)?.focus({ preventScroll: true }); onChange(likely.id); }}>{t('oeeProfiles.use_it')}</Button>
                    </div>
                )}
                {value !== null && <TagCheck tagId={value} role={role} band={band} />}
                {children}
            </div>
        </div>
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
            {isPending ? <p className="flex items-center gap-2"><Loader2 size={16} className="animate-spin" /> {t('oeeProfiles.checking')}</p>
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
        r.coverage !== null && r.coverage < 95 && t('oeeProfiles.data_for', { value: formatPercent(r.coverage, 0, lang) }),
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
