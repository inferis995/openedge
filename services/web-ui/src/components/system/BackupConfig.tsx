import { useState, type ReactNode } from 'react';
import { AlertCircle, CheckCircle, ChevronDown, ChevronUp, Loader2, PlugZap } from '@/components/icons';
import { toast } from 'sonner';
import { Trans, useTranslation } from 'react-i18next';

import { backupApi, type BackupAuditEntry } from '@/api/backup';
import { systemApi, GlobalSettings } from '@/api/system';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { when } from '@/lib/backup';
import type { StatusTone } from '@/lib/status';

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
        try { setAudit(await backupApi.audit()); } catch { /* best-effort */ }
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

    const err = (m?: string) => m ? <p className="mt-1 flex items-center gap-1 text-xs text-destructive" role="alert"><AlertCircle size={12} aria-hidden />{m}</p> : null;
    const s3Field = (id: string, label: string, control: ReactNode, wide = false) => (
        <div className={wide ? 'grid gap-1 md:col-span-2' : 'grid gap-1'}>
            <Label htmlFor={id} className="text-xs">{label}</Label>
            {control}
        </div>
    );

    return (
        <div className="space-y-6">
            <SettingsCard title={t('backup.title')} description={t('backup.desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void handleSave()} onReset={seed} />}>
                <div className="divide-y">
                    <SettingsField id="bk-enabled" label={t('backup.auto')} help={t('backup.auto_off')}>
                        <div className="flex items-center gap-3">
                            <Switch id="bk-enabled" checked={enabled} onCheckedChange={(v) => set('backup_enabled', String(v))} />
                            <StatusBadge tone={enabled ? 'good' : 'neutral'}>{enabled ? t('backup.enabled') : t('backup.disabled')}</StatusBadge>
                        </div>
                    </SettingsField>
                    {enabled && (
                        <>
                            <SettingsField id="bk-preset" label={t('backup.schedule')}
                                help={<>{timeZone && <>{t('backup.schedule_zone', { zone: timeZone })} </>}{preset === 'custom' ? t('settingsUx.backup.cron_help') : `Cron: ${preset}`}</>}>
                                <div className="space-y-2">
                                    <NativeSelect id="bk-preset" value={preset} className="w-full max-w-sm"
                                        onChange={(e) => { setCustom(e.target.value === 'custom'); if (e.target.value !== 'custom') set('backup_schedule', e.target.value); }}>
                                        {SCHEDULES.map(s => <option key={s.value} value={s.value}>{t(s.label)}</option>)}
                                    </NativeSelect>
                                    {preset === 'custom' && (
                                        <Input {...field('backup_schedule')} aria-label={t('backup.sched_custom')}
                                            placeholder="0 3 * * *" className="max-w-sm font-mono text-xs" aria-invalid={!!errCron} />
                                    )}
                                    {err(errCron)}
                                </div>
                            </SettingsField>
                            <SettingsField id="bk-test" label={t('backup.test_schedule')} help={t('backup.test_schedule_help')}>
                                <NativeSelect id="bk-test" className="w-full max-w-sm" {...field('backup_test_schedule')}>
                                    {TESTS.map((v) => <option key={v} value={v}>{t(`backup.test_${v}`)}</option>)}
                                </NativeSelect>
                            </SettingsField>
                        </>
                    )}
                    <SettingsField id="bk-retention" label={t('backup.retention')} help={t('backup.retention_hint')}>
                        <Input id="bk-retention" type="number" min={1} max={3650} className="max-w-[10rem]"
                            {...field('backup_retention_days')} aria-invalid={!!errRetention} />
                        {err(errRetention)}
                    </SettingsField>
                    <SettingsField id="bk-age" label={t('backup.encryption')}
                        help={<><Trans i18nKey="backup.encryption_hint" components={{ code: <code /> }} /> {t('backup.encryption_empty')}</>}>
                        <Input id="bk-age" {...field('backup_age_recipient')} placeholder="age1..." className="font-mono text-xs" />
                        {now.backup_age_recipient && (
                            <p className="mt-1 flex items-start gap-1 text-xs text-status-warning"><AlertCircle size={12} className="mt-0.5 shrink-0" aria-hidden />{t('backup.encryption_warn')}</p>
                        )}
                    </SettingsField>
                    <SettingsField id="bk-s3" label={t('backup.offsite')} help={t('backup.offsite_hint')}>
                        <div className="space-y-3">
                            <Switch id="bk-s3" checked={s3} onCheckedChange={(v) => set('backup_s3_enabled', String(v))} />
                            {s3 && (
                                <>
                                    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                                        {s3Field('bk-endpoint', t('backup.endpoint'),
                                            <Input id="bk-endpoint" {...field('backup_s3_endpoint')} placeholder="https://minio.example.com:9000" className="text-xs" />, true)}
                                        {s3Field('bk-bucket', t('backup.bucket'), <>
                                            <Input id="bk-bucket" {...field('backup_s3_bucket')} placeholder="my-openedge-backups" className="text-xs" aria-invalid={!!errBucket} />
                                            {err(errBucket)}
                                        </>)}
                                        {s3Field('bk-prefix', t('backup.prefix'),
                                            <Input id="bk-prefix" {...field('backup_s3_prefix')} placeholder="openedge/plant-1" className="text-xs" />)}
                                        {s3Field('bk-ak', t('backup.access_key'),
                                            <Input id="bk-ak" {...field('backup_s3_access_key')} autoComplete="off" className="font-mono text-xs" />)}
                                        {s3Field('bk-sk', t('backup.secret_key'), <>
                                            <Input id="bk-sk" type="password" {...field('backup_s3_secret_key')} autoComplete="new-password" className="font-mono text-xs" />
                                            {!!initial?.backup_s3_access_key && <p className="text-xs text-muted-foreground">{t('backup.secret_kept')}</p>}
                                        </>)}
                                        {s3Field('bk-region', t('backup.region'),
                                            <Input id="bk-region" {...field('backup_s3_region')} placeholder="us-east-1" className="text-xs" />)}
                                        {s3Field('bk-addressing', t('backup.addressing'),
                                            <NativeSelect id="bk-addressing" className="w-full max-w-sm" {...field('backup_s3_addressing')}>
                                                {ADDRESSING.map((v) => <option key={v} value={v}>{t(`backup.addressing_${v.replace('-', '_')}`)}</option>)}
                                            </NativeSelect>)}
                                        {s3Field('bk-s3-retention', t('backup.s3_retention'), <>
                                            <Input id="bk-s3-retention" type="number" min={0} max={3650} {...field('backup_s3_retention_days')} className="max-w-[10rem] text-xs" aria-invalid={!!errS3Retention} />
                                            <p className="text-xs text-muted-foreground">{t('backup.s3_retention_help')}</p>
                                            {err(errS3Retention)}
                                        </>)}
                                    </div>
                                    <Button type="button" variant="outline" size="sm" disabled={testing || !!errBucket} onClick={() => void handleTest()}>
                                        {testing ? <Loader2 size={14} className="mr-2 animate-spin" aria-hidden /> : <PlugZap size={14} className="mr-2" aria-hidden />}
                                        {t('backup.s3_test')}
                                    </Button>
                                    {tested && (
                                        <p role="status" className={`flex items-start gap-1 break-words text-xs ${tested.ok ? 'text-status-good' : 'text-destructive'}`}>
                                            {tested.ok ? <CheckCircle size={14} className="shrink-0" aria-hidden /> : <AlertCircle size={14} className="shrink-0" aria-hidden />}
                                            {tested.text}
                                        </p>
                                    )}
                                </>
                            )}
                        </div>
                    </SettingsField>
                </div>
            </SettingsCard>

            {/* Audit log */}
            <div className="overflow-hidden rounded-lg border bg-card">
                <button type="button" onClick={toggleAudit} aria-expanded={showAudit}
                    className="flex w-full items-center justify-between px-4 py-3 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground">
                    <span>{t('backup.audit')}</span>
                    {showAudit ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
                </button>
                {showAudit && (
                    <div className="max-h-64 overflow-y-auto border-t">
                        {auditLoading && (
                            <div className="flex justify-center py-4">
                                <Loader2 size={16} className="animate-spin text-muted-foreground" />
                            </div>
                        )}
                        {!auditLoading && audit.length === 0 && (
                            <p className="py-4 text-center text-xs text-muted-foreground">{t('backup.audit_empty')}</p>
                        )}
                        {!auditLoading && audit.map(e => (
                            <div key={e.id} className="flex items-start gap-2 border-b px-4 py-2 text-xs last:border-0">
                                <StatusBadge tone={actionTone(e.action)} className="mt-0.5 shrink-0">
                                    {t(`backup.action.${e.action}`, { defaultValue: e.action.replace(/_/g, ' ') })}
                                </StatusBadge>
                                <div className="min-w-0 flex-1">
                                    <p className="truncate font-mono text-foreground">{e.filename || '—'}</p>
                                    <p className="truncate text-muted-foreground" title={e.details}>{e.details}</p>
                                </div>
                                <div className="shrink-0 text-right text-muted-foreground">
                                    <p>{e.user_email || t('backup.by_system')}</p>
                                    <p>{when(e.created_at)}</p>
                                </div>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </div>
    );
};

export default BackupConfig;
