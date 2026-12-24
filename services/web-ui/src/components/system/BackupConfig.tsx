import { useState } from 'react';
import { Loader2, PlugZap } from '@/components/icons';
import { toast } from 'sonner';
import { Trans, useTranslation } from 'react-i18next';

import { backupApi, type BackupAuditEntry } from '@/api/backup';
import { systemApi, GlobalSettings } from '@/api/system';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { DataTablePagination } from '@/components/ui/data-table';
import { Field, PasswordInput } from '@/components/ui/field';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { when } from '@/lib/backup';
import type { StatusTone } from '@/lib/status';
import { NativeSelect } from '@/components/ui/native-select';

const SCHEDULES = [
    { value: '0 3 * * *',    label: 'backup.sched_03' },
    { value: '0 2 * * *',    label: 'backup.sched_02' },
    { value: '0 4 * * *',    label: 'backup.sched_04' },
    { value: '0 */6 * * *',  label: 'backup.sched_6h' },
    { value: '0 */12 * * *', label: 'backup.sched_12h' },
    { value: 'custom',       label: 'backup.sched_custom' },
];
const TESTS = ['monthly', 'weekly', 'off'];
const ADDRESSING = ['auto', 'path', 'virtual-host'];

const SELECT = 'w-full max-w-sm';

/** The form: the backup_* settings as text, defaults where the server has none. */
const DEFAULTS = {
    backup_enabled: 'true',
    backup_schedule: '0 3 * * *',
    backup_retention_days: '30',
    backup_test_schedule: 'monthly',
    backup_age_recipient: '',
    backup_s3_enabled: 'false',
    backup_s3_bucket: '',
    backup_s3_endpoint: '',
    backup_s3_region: 'us-east-1',
    backup_s3_prefix: '',
    backup_s3_access_key: '',
    backup_s3_secret_key: '',
    backup_s3_addressing: 'auto',
    backup_s3_retention_days: '0',
};
type Form = typeof DEFAULTS;
const KEYS = Object.keys(DEFAULTS) as (keyof Form)[];

const formOf = (v?: GlobalSettings | null): Form => {
    const form = { ...DEFAULTS };
    for (const k of KEYS) form[k] = v?.[k] ?? DEFAULTS[k];
    return form;
};
const trimmed = (f: Form): Form => Object.fromEntries(KEYS.map((k) => [k, f[k].trim()])) as Form;
const isDays = (s: string, min: number) => /^\d+$/.test(s) && Number(s) >= min && Number(s) <= 3650;

interface Props {
    initial?: GlobalSettings | null;
    /** The zone the server reads the schedule in; unknown while it loads. */
    timeZone?: string;
    onSaved?: () => void;
}

const actionTone = (action: string): StatusTone => {
    if (action.includes('failed'))  return 'critical';
    if (action.includes('warning')) return 'warning';
    if (action.includes('restore')) return 'warning';
    if (action.includes('deleted') || action.includes('skipped')) return 'neutral';
    return 'good';
};

const BackupConfig = ({ initial, timeZone, onSaved }: Props) => {
    const { t } = useTranslation();
    const [form, setForm]                 = useState<Form>(() => formOf(initial));
    const [custom, setCustom]             = useState(false);
    const [saving, setSaving]             = useState(false);
    const [testing, setTesting]           = useState(false);
    const [tested, setTested]             = useState<{ ok: boolean; text: string } | null>(null);
    const [showAudit, setShowAudit]       = useState(false);
    const [audit, setAudit]               = useState<BackupAuditEntry[]>([]);
    const [auditLoading, setAuditLoading] = useState(false);
    const [auditError, setAuditError]     = useState<unknown>(null);
    const { visible: entries, ...pagination } = usePagination(audit, 10);

    // Seed the form when the settings arrive (or change after a save).
    // Adjusted during render rather than in an effect, so the stale form is never painted.
    const [seededFrom, setSeededFrom] = useState(initial);
    const seed = () => {
        setForm(formOf(initial));
        setCustom(false);
        setTested(null);
    };
    if (seededFrom !== initial) {
        setSeededFrom(initial);
        seed();
    }

    const set = (k: keyof Form, v: string) => {
        setForm((f) => ({ ...f, [k]: v }));
        if (k.startsWith('backup_s3_')) setTested(null);
    };
    const field = (k: keyof Form) => ({ value: form[k], onChange: (e: { target: { value: string } }) => set(k, e.target.value) });

    const loadAudit = async () => {
        setAuditLoading(true);
        setAuditError(null);
        try { setAudit(await backupApi.audit()); } catch (e) { setAuditError(e); }
        setAuditLoading(false);
    };

    const toggleAudit = () => {
        if (!showAudit) void loadAudit();
        setShowAudit(v => !v);
    };

    const now = trimmed(form);
    const enabled = form.backup_enabled === 'true';
    const s3 = form.backup_s3_enabled === 'true';
    const preset = custom || !SCHEDULES.some((s) => s.value === form.backup_schedule) ? 'custom' : form.backup_schedule;
    const errRetention = isDays(now.backup_retention_days, 1) ? undefined : t('backup.err_retention');
    // Only what is on the page can be wrong, or nobody could tell why it does not save.
    const errCron = enabled && now.backup_schedule.split(/\s+/).length !== 5 ? t('backup.err_cron') : undefined;
    const errBucket = s3 && !now.backup_s3_bucket ? t('backup.err_bucket') : undefined;
    const errS3Retention = !s3 || isDays(now.backup_s3_retention_days, 0) ? undefined : t('backup.err_s3_retention');
    const valid = !errRetention && !errCron && !errBucket && !errS3Retention;
    const dirty = JSON.stringify(now) !== JSON.stringify(trimmed(formOf(initial)));

    const handleSave = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            // The server refuses a wrong value even where it is not used: what is hidden stays as it is stored.
            const hidden: (keyof Form)[] = [...(enabled ? [] : ['backup_schedule' as const]), ...(s3 ? [] : ['backup_s3_retention_days' as const])];
            await systemApi.updateSettings({ backup: Object.fromEntries(KEYS.filter((k) => !hidden.includes(k)).map((k) => [k, now[k]])) });
            toast.success(t('backup.saved'));
            onSaved?.();
        } catch (e: unknown) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };

    const handleTest = async () => {
        setTesting(true);
        setTested(null);
        try {
            const r = await backupApi.testS3(Object.fromEntries(KEYS.filter((k) => k.startsWith('backup_s3_')).map((k) => [k, now[k]])));
            if (r.ok) setTested({ ok: true, text: r.delete_refused ? t('backup.s3_ok_no_delete') : t('backup.s3_ok') });
            else setTested({ ok: false, text: r.error ?? '' });
        } catch (e: unknown) {
            setTested({ ok: false, text: formatApiError(e).message });
        } finally {
            setTesting(false);
        }
    };

    const err = (m?: string) => m ? <p className="mt-1 text-xs font-medium text-status-critical" role="alert">{m}</p> : null;
    return (
        <div className="space-y-6">
            <SettingsCard title={t('backup.title')} description={t('backup.desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void handleSave()} onReset={seed} />}>
                <div className="divide-y">
                    <SettingsField id="bk-enabled" label={t('backup.auto')} help={t('backup.auto_off')}>
                        <Switch id="bk-enabled" checked={enabled} onCheckedChange={(v) => set('backup_enabled', String(v))} />
                    </SettingsField>
                    {enabled && (
                        <>
                            <SettingsField id="bk-preset" label={t('backup.schedule')}
                                help={<>{timeZone && t('backup.schedule_zone', { zone: timeZone })}{preset === 'custom' && <> {t('settingsUx.backup.cron_help')}</>}</>}>
                                <div className="space-y-2">
                                    <NativeSelect id="bk-preset" value={preset} className={SELECT}
                                        onChange={(e) => { setCustom(e.target.value === 'custom'); if (e.target.value !== 'custom') set('backup_schedule', e.target.value); }}>
                                        {SCHEDULES.map(s => <option key={s.value} value={s.value}>{t(s.label)}</option>)}
                                    </NativeSelect>
                                    {preset === 'custom' && (
                                        <Input {...field('backup_schedule')} aria-label={t('backup.sched_custom')}
                                            placeholder="0 3 * * *" className="max-w-sm font-mono" aria-invalid={!!errCron} />
                                    )}
                                    {err(errCron)}
                                </div>
                            </SettingsField>
                            <SettingsField id="bk-test" label={t('backup.test_schedule')} help={t('backup.test_schedule_help')}>
                                <NativeSelect id="bk-test" className={SELECT} {...field('backup_test_schedule')}>
                                    {TESTS.map((v) => <option key={v} value={v}>{t(`backup.test_${v}`)}</option>)}
                                </NativeSelect>
                            </SettingsField>
                        </>
                    )}
                    <SettingsField id="bk-retention" label={t('backup.retention')} help={t('backup.retention_hint')}>
                        <div className="flex items-center gap-2">
                            <Input id="bk-retention" type="number" min={1} max={3650} className="w-24"
                                {...field('backup_retention_days')} aria-invalid={!!errRetention} />
                            <span className="text-sm text-muted-foreground">{t('systemPage.days')}</span>
                        </div>
                        {err(errRetention)}
                    </SettingsField>
                    <SettingsField id="bk-age" label={t('backup.encryption')}
                        help={<><Trans i18nKey="backup.encryption_hint" components={{ code: <code /> }} /> {t('backup.encryption_empty')}</>}>
                        <Input id="bk-age" {...field('backup_age_recipient')} placeholder="age1..." className="font-mono" />
                        {now.backup_age_recipient && (
                            <p className="mt-1 text-xs font-medium text-status-warning">{t('backup.encryption_warn')}</p>
                        )}
                    </SettingsField>
                    <SettingsField id="bk-s3" label={t('backup.offsite')} help={t('backup.offsite_hint')}>
                        <Switch id="bk-s3" checked={s3} onCheckedChange={(v) => set('backup_s3_enabled', String(v))} />
                    </SettingsField>
                    {s3 && (
                        <div className="space-y-4 pt-4">
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={t('backup.endpoint')} htmlFor="bk-endpoint" hint={t('backup.endpoint_hint')} className="sm:col-span-2">
                                    <Input id="bk-endpoint" {...field('backup_s3_endpoint')} placeholder="https://minio.example.com:9000" className="font-mono" />
                                </Field>
                                <Field label={t('backup.bucket')} htmlFor="bk-bucket" error={errBucket}>
                                    <Input id="bk-bucket" {...field('backup_s3_bucket')} placeholder="my-openedge-backups" aria-invalid={!!errBucket} />
                                </Field>
                                <Field label={t('backup.prefix')} htmlFor="bk-prefix" optional>
                                    <Input id="bk-prefix" {...field('backup_s3_prefix')} placeholder="openedge/plant-1" />
                                </Field>
                                <Field label={t('backup.access_key')} htmlFor="bk-ak">
                                    <Input id="bk-ak" {...field('backup_s3_access_key')} autoComplete="off" className="font-mono" />
                                </Field>
                                <Field label={t('backup.secret_key')} htmlFor="bk-sk" hint={initial?.backup_s3_access_key ? t('backup.secret_kept') : undefined}>
                                    <PasswordInput id="bk-sk" {...field('backup_s3_secret_key')} autoComplete="new-password" className="font-mono" />
                                </Field>
                                <Field label={t('backup.region')} htmlFor="bk-region">
                                    <Input id="bk-region" {...field('backup_s3_region')} placeholder="us-east-1" />
                                </Field>
                                <Field label={t('backup.addressing')} htmlFor="bk-addressing">
                                    <NativeSelect id="bk-addressing" className="w-full" {...field('backup_s3_addressing')}>
                                        {ADDRESSING.map((v) => <option key={v} value={v}>{t(`backup.addressing_${v.replace('-', '_')}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('backup.s3_retention')} htmlFor="bk-s3-retention" hint={t('backup.s3_retention_help')} error={errS3Retention}>
                                    <Input id="bk-s3-retention" type="number" min={0} max={3650} {...field('backup_s3_retention_days')} className="w-24" aria-invalid={!!errS3Retention} />
                                </Field>
                            </div>
                            <Button type="button" variant="outline" size="sm" disabled={testing || !!errBucket} onClick={() => void handleTest()}>
                                {testing ? <Loader2 size={16} className="animate-spin" aria-hidden /> : <PlugZap size={16} aria-hidden />}
                                {t('backup.s3_test')}
                            </Button>
                            {tested && (
                                <div role="status" className={`break-words border-l-4 px-3 py-2 text-sm font-medium ${tested.ok ? 'border-signal-good bg-status-good/8' : 'border-signal-critical bg-status-critical/8 text-status-critical'}`}>
                                    {tested.text}
                                </div>
                            )}
                        </div>
                    )}
                </div>
            </SettingsCard>

            <Section title={t('backup.audit')} description={t('backup.audit_desc')}
                actions={<Button variant="outline" size="sm" aria-expanded={showAudit} onClick={toggleAudit}>{showAudit ? t('common.hide') : t('common.show')}</Button>}>
                {showAudit && auditLoading && <PageSkeleton rows={3} />}
                {showAudit && !auditLoading && auditError !== null && <ErrorState error={auditError} onRetry={() => void loadAudit()} />}
                {showAudit && !auditLoading && auditError === null && (
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {audit.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{t('backup.audit_empty')}</p> : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('backup.col_when')}</TableHead>
                                        <TableHead>{t('backup.col_what')}</TableHead>
                                        <TableHead>{t('backup.col_details')}</TableHead>
                                        <TableHead>{t('backup.col_who')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {entries.map((e) => (
                                        <TableRow key={e.id}>
                                            <TableCell className="whitespace-nowrap">{when(e.created_at)}</TableCell>
                                            <TableCell><StatusBadge tone={actionTone(e.action)}>{t(`backup.action.${e.action}`, { defaultValue: e.action.replace(/_/g, ' ') })}</StatusBadge></TableCell>
                                            <TableCell>
                                                <div className="min-w-0 max-w-md">
                                                    {e.filename && <div className="break-all font-mono text-xs">{e.filename}</div>}
                                                    {e.details && <div className="break-words text-xs text-muted-foreground">{e.details}</div>}
                                                    {!e.filename && !e.details && <span className="text-muted-foreground">–</span>}
                                                </div>
                                            </TableCell>
                                            <TableCell>{e.user_email || t('backup.by_system')}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                )}
                {showAudit && !auditLoading && <DataTablePagination {...pagination} />}
            </Section>
        </div>
    );
};

export default BackupConfig;
