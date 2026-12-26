import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Info, Plus, RadioTower } from '@/components/icons';
import { siemApi, type Destination } from '@/api/siem';
import { DestinationDialog } from '@/components/incidents/DestinationDialog';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

const STATE_TONE: Record<Destination['status']['state'], StatusTone> = {
    ok: 'good', retrying: 'warning', failing: 'critical', overflow: 'critical', idle: 'neutral', disabled: 'neutral',
};

/**
 * Impostazioni › Moduli › Esportazione SIEM: where the security events go,
 * in which format, and how each destination is doing (queue, last error).
 * A global administrator also manages the platform-wide destinations.
 */
export default function SiemSettingsPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { org, isGlobal } = useAssessmentOrg();
    const [platform, setPlatform] = useState(false);
    const [editing, setEditing] = useState<Destination | 'new' | null>(null);
    const [deleting, setDeleting] = useState<Destination | null>(null);
    const scopeOrg = platform ? null : org;
    const meta = useQuery({ queryKey: ['siem', 'meta', org], queryFn: () => siemApi.meta(org), enabled: !!org || isGlobal });
    const list = useQuery({ queryKey: ['siem', 'list', scopeOrg, platform], queryFn: () => siemApi.list(scopeOrg, platform), enabled: platform || !!org,
        refetchInterval: 10_000 });
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['siem'] });
    const test = useMutation({
        mutationFn: (d: Destination) => siemApi.test(scopeOrg, platform, d.id),
        onSuccess: (r) => (r.ok ? toast.success(t('siem.test_ok', { ms: r.latency_ms })) : toast.error(t('siem.test_failed', { error: r.error }))),
        onError: (e) => showApiError(e, t('siem.test_failed', { error: '' })),
    });
    const retry = useMutation({
        mutationFn: (d: Destination) => siemApi.retry(scopeOrg, platform, d.id),
        onSuccess: (r) => { if (r.error) toast.error(r.error); else toast.success(t('siem.retry_ok', { count: r.sent })); invalidate(); },
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    const toggle = useMutation({
        mutationFn: (d: Destination) => siemApi.save(scopeOrg, platform, { enabled: !d.enabled }, d.id),
        onSuccess: invalidate,
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    const remove = useMutation({
        mutationFn: (d: Destination) => siemApi.remove(scopeOrg, platform, d.id),
        onSuccess: invalidate,
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    if (!org && !isGlobal) return <EmptyState className="rounded-lg border bg-card" icon={RadioTower} title={t('nis2.pick_org')} />;
    const rows = list.data ?? [];
    const add = <Button onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden />{t('siem.new')}</Button>;
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('siem.title')} description={t('siem.help')} actions={rows.length > 0 ? add : undefined}
                secondaryActions={isGlobal ? (
                    <Segmented value={platform ? 'platform' : 'org'} onValueChange={(v) => setPlatform(v === 'platform')} label={t('siem.scope')}
                        options={[{ value: 'org', label: t('siem.scope_org'), disabled: !org }, { value: 'platform', label: t('siem.scope_platform') }]} />
                ) : undefined} />
            {platform && <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('siem.platform_help')}</AlertDescription></Alert>}
            {!platform && !org ? <EmptyState className="rounded-lg border bg-card" icon={RadioTower} title={t('nis2.pick_org')} /> : (
                <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    {rows.length === 0
                        ? <div className="rounded-lg border bg-card"><EmptyState icon={RadioTower} title={t('siem.empty')} description={t('siem.empty_help')} action={add} /></div>
                        : (
                            <ul className="divide-y rounded-lg border bg-card">
                                {rows.map((d) => (
                                    <DestinationRow key={d.id} d={d} busy={test.isPending || retry.isPending} onTest={() => test.mutate(d)} onRetry={() => retry.mutate(d)}
                                        onToggle={() => toggle.mutate(d)} onEdit={() => setEditing(d)} onDelete={() => setDeleting(d)} />
                                ))}
                            </ul>
                        )}
                </QueryState>
            )}
            {meta.data && <Examples examples={meta.data.examples} />}
            {editing && meta.data && (
                <DestinationDialog key={editing === 'new' ? 'new' : editing.id} dest={editing === 'new' ? null : editing} categories={meta.data.categories}
                    onClose={() => setEditing(null)} onSave={async (body, id) => { await siemApi.save(scopeOrg, platform, body, id); invalidate(); setEditing(null); toast.success(t('common.saved')); }} />
            )}
            <ConfirmDialog open={!!deleting} title={t('siem.delete_title')} description={t('siem.delete_help', { name: deleting?.name ?? '' })} destructive
                confirmLabel={t('common.delete')} onCancel={() => setDeleting(null)} onConfirm={() => { if (deleting) remove.mutate(deleting); setDeleting(null); }} />
        </div>
    );
}

/** A destination: whether it receives, where it is, what it gets; the figures that say events were lost stand out only when they are not zero. */
function DestinationRow({ d, busy, onTest, onRetry, onToggle, onEdit, onDelete }: {
    d: Destination; busy: boolean; onTest: () => void; onRetry: () => void; onToggle: () => void; onEdit: () => void; onDelete: () => void;
}) {
    const { t, i18n } = useTranslation();
    const nf = new Intl.NumberFormat(i18n.language);
    const when = (ts?: string) => (ts ? new Date(ts).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' }) : '–');
    const s = d.status;
    const figure = (label: string, n: number, lost = false) => (
        <div className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className={cn('text-lg font-semibold leading-tight', lost && n > 0 && 'text-status-critical')}>{nf.format(n)}</dd>
        </div>
    );
    return (
        <li className="space-y-3 p-4 text-sm sm:px-5">
            <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                <div className="min-w-0 space-y-0.5">
                    <p className="flex flex-wrap items-center gap-x-3 gap-y-1"><span className="text-base font-semibold">{d.name}</span>
                        <StatusBadge tone={STATE_TONE[s.state]} pulse={s.state === 'failing'}>{t(`siem.state.${s.state}`)}</StatusBadge></p>
                    <p>{t(`siem.transport.${d.transport}`)}, {t(`siem.format.${d.format}`)} <span className="ml-1 break-all font-mono text-xs text-muted-foreground">{d.transport === 'https' ? d.url : `${d.host}:${d.port}`}</span></p>
                    <p className="text-muted-foreground">
                        {d.categories.length ? d.categories.map((c) => t(`siem.cat.${c}`)).join(', ') : t('siem.all_categories')}{d.min_severity > 0 && <>, {t('siem.min_severity_short', { n: d.min_severity })}</>}
                    </p>
                </div>
                <RowActions label={d.name} actions={[
                    { id: 'test', label: t('siem.test'), onSelect: onTest, disabled: busy, primary: true },
                    ...(s.queued > 0 ? [{ id: 'retry', label: t('siem.retry'), onSelect: onRetry, disabled: busy, primary: true }] : []),
                    { id: 'edit', label: t('common.edit'), onSelect: onEdit },
                    { id: 'toggle', label: t(d.enabled ? 'siem.disable' : 'siem.enable'), onSelect: onToggle },
                    { id: 'delete', label: t('common.delete'), onSelect: onDelete, destructive: true, separatorBefore: true },
                ]} />
            </div>
            <dl className="grid grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-[repeat(4,minmax(5rem,auto))_minmax(0,2fr)]">
                {figure(t('siem.sent'), s.sent_total)}
                {figure(t('siem.queued'), s.queued)}
                {figure(t('siem.dropped'), s.dropped_total, true)}
                {figure(t('siem.rejected'), s.rejected_total, true)}
                <div className="col-span-2 min-w-0 sm:col-span-1">
                    <dt className="text-xs text-muted-foreground">{t('siem.last_success')}</dt>
                    <dd className="leading-7">{when(s.last_success_at)}</dd>
                </div>
            </dl>
            {s.last_error && (
                <div className={cn('border-l-4 pl-3', d.enabled && s.consecutive_failures > 0 ? 'border-signal-critical' : 'border-border')}>
                    <p className="break-words">{t('siem.last_error', { time: when(s.last_error_at) })}: {s.last_error}</p>
                    {s.consecutive_failures > 0 && <p className="text-muted-foreground">{t('siem.next_attempt', { time: when(s.next_attempt_at) })}</p>}
                </div>
            )}
            {s.oldest_queued_at && <p className="text-muted-foreground">{t('siem.oldest', { time: when(s.oldest_queued_at) })}</p>}
        </li>
    );
}

/** The same event in the format one chooses: what who writes the SIEM's parser needs. */
function Examples({ examples }: { examples: Record<string, string> }) {
    const { t } = useTranslation();
    const formats = Object.keys(examples);
    const [format, setFormat] = useState(formats.includes('rfc5424') ? 'rfc5424' : formats[0]);
    return (
        <SettingsCard title={t('siem.mapping')} description={t('siem.mapping_help')} actions={(
            <NativeSelect aria-label={t('siem.format_label')} className="max-w-44" value={format} onChange={(e) => setFormat(e.target.value)}>
                {formats.map((k) => <option key={k} value={k}>{t(`siem.format.${k}`, { defaultValue: k })}</option>)}
            </NativeSelect>
        )}>
            <pre className="whitespace-pre-wrap break-all rounded-md bg-muted p-3 font-mono text-xs">{examples[format]}</pre>
        </SettingsCard>
    );
}
