import { useState } from 'react';
import { AlertCircle, ChevronDown, ChevronUp, Loader2, PlayCircle } from '@/components/icons';
import { toast } from 'sonner';

import { systemApi, GlobalSettings } from '@/api/system';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { StatusBadge } from '@/components/ui/status-badge';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { showApiError } from '@/lib/api-error-handler';
import type { StatusTone } from '@/lib/status';
import { Trans, useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import { NativeSelect } from '@/components/ui/native-select';

// Byte sizes the way somebody reading a confirmation reads them. Exact figures
// live in the audit log.
const formatBytes = (n: number): string => {
    if (!Number.isFinite(n) || n < 1024) return `${n} B`;
    const units = ['KB', 'MB', 'GB', 'TB'];
    let value = n / 1024;
    let i = 0;
    while (value >= 1024 && i < units.length - 1) {
        value /= 1024;
        i++;
    }
    return `${value.toFixed(1)} ${units[i]}`;
};

const SCHEDULES = [
    { value: '0 3 * * *',    label: 'backup.sched_03' },
    { value: '0 2 * * *',    label: 'backup.sched_02' },
    { value: '0 4 * * *',    label: 'backup.sched_04' },
    { value: '0 */6 * * *',  label: 'backup.sched_6h' },
    { value: '0 */12 * * *', label: 'backup.sched_12h' },
    { value: 'custom',       label: 'backup.sched_custom' },
];

interface Props {
    initial?: GlobalSettings | null;
    onSaved?: () => void;
}

interface AuditEntry {
    id: number;
    action: string;
    filename: string;
    user_email: string;
    ip_addr: string;
    details: string;
    created_at: string;
}

const actionTone = (action: string): StatusTone => {
    if (action.includes('failed'))  return 'critical';
    if (action.includes('restore')) return 'warning';
    if (action.includes('deleted')) return 'neutral';
    return 'good';
};

const BackupConfig = ({ initial, onSaved }: Props) => {
    const { t } = useTranslation();
    const [enabled, setEnabled]           = useState(true);
    const [preset, setPreset]             = useState('0 3 * * *');
    const [customCron, setCustomCron]     = useState('0 3 * * *');
    const [retention, setRetention]       = useState('30');
    const [ageRecipient, setAgeRecipient] = useState('');

    // S3 / MinIO
    const [s3Enabled, setS3Enabled]       = useState(false);
    const [s3Bucket, setS3Bucket]         = useState('');
    const [s3Endpoint, setS3Endpoint]     = useState('');
    const [s3Region, setS3Region]         = useState('us-east-1');
    const [s3AccessKey, setS3AccessKey]   = useState('');
    const [s3SecretKey, setS3SecretKey]   = useState('');

    const [saving, setSaving]             = useState(false);
    const [running, setRunning]           = useState(false);
    const [showAudit, setShowAudit]       = useState(false);
    const [audit, setAudit]               = useState<AuditEntry[]>([]);
    const [auditLoading, setAuditLoading] = useState(false);

    // Seed the form when initial settings arrive (or change after a save).
    // Adjusted during render rather than in an effect, so the stale form is never painted.
    const [seededFrom, setSeededFrom] = useState<{ v: Props['initial'] } | null>(null);
    const seed = (initial?: GlobalSettings | null) => {
        if (initial) {
            setEnabled((initial.backup_enabled ?? 'true') !== 'false');

            const sched = initial.backup_schedule ?? '0 3 * * *';
            const known = SCHEDULES.find(s => s.value === sched);
            setPreset(known ? sched : 'custom');
            if (!known) setCustomCron(sched);

            setRetention(initial.backup_retention_days ?? '30');
            setAgeRecipient(initial.backup_age_recipient ?? '');

            setS3Enabled(initial.backup_s3_enabled === 'true');
            setS3Bucket(initial.backup_s3_bucket ?? '');
            setS3Endpoint(initial.backup_s3_endpoint ?? '');
            setS3Region(initial.backup_s3_region ?? 'us-east-1');
            setS3AccessKey(initial.backup_s3_access_key ?? '');
            setS3SecretKey(initial.backup_s3_secret_key ?? '');
        }
    };
    if (seededFrom === null || seededFrom.v !== initial) {
        setSeededFrom({ v: initial });
        seed(initial);
    }

    const loadAudit = async () => {
        setAuditLoading(true);
        try { setAudit(await systemApi.getBackupAudit()); } catch { /* best-effort */ }
        setAuditLoading(false);
    };

    const toggleAudit = () => {
        if (!showAudit) loadAudit();
        setShowAudit(v => !v);
    };

    const schedule = preset === 'custom' ? customCron.trim() : preset;
    const errRetention = (() => {
        const r = Number(retention);
        return !Number.isInteger(r) || r < 1 || r > 3650 ? t('backup.err_retention') : undefined;
    })();
    const errCron = schedule.split(/\s+/).length !== 5 ? t('backup.err_cron') : undefined;
    const errBucket = s3Enabled && !s3Bucket.trim() ? t('backup.err_bucket') : undefined;
    const valid = !enabled || (!errRetention && !errCron && !errBucket);

    // What the server has, to tell what changed.
    const formOf = (v?: GlobalSettings | null) => {
        const sched = v?.backup_schedule ?? '0 3 * * *';
        return JSON.stringify([(v?.backup_enabled ?? 'true') !== 'false', sched, v?.backup_retention_days ?? '30',
            v?.backup_age_recipient ?? '', v?.backup_s3_enabled === 'true', v?.backup_s3_bucket ?? '', v?.backup_s3_endpoint ?? '',
            v?.backup_s3_region ?? 'us-east-1', v?.backup_s3_access_key ?? '', v?.backup_s3_secret_key ?? '']);
    };
    const dirty = JSON.stringify([enabled, schedule, retention.trim(), ageRecipient.trim(), s3Enabled, s3Bucket.trim(), s3Endpoint.trim(),
        s3Region.trim(), s3AccessKey.trim(), s3SecretKey.trim()]) !== formOf(initial);

    // Runs the scheduled backup on demand. Deliberately the same code path the
    // scheduler uses: a button that exercised a copy of it would confirm
    // nothing about the backup that runs at three in the morning.
    const handleRunNow = async () => {
        setRunning(true);
        try {
            const r = await systemApi.runBackupNow();
            toast.success(t('backup.run_ok', { file: r.filename, size: formatBytes(r.size_bytes) }));
            onSaved?.();
        } catch (e: unknown) {
            // The server already logged, audited and notified this failure; the
            // operator pressed the button, so they get the reason on screen too.
            const detail = (e as { response?: { data?: { error?: string } } })?.response?.data?.error;
            toast.error(t('backup.run_failed', { reason: detail ?? (e as Error)?.message ?? t('backup.unknown_error') }));
        } finally {
            setRunning(false);
        }
    };

    const handleSave = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            await systemApi.updateSettings({
                backup: {
                    backup_enabled:        enabled ? 'true' : 'false',
                    backup_schedule:       schedule,
                    backup_retention_days: retention.trim(),
                    backup_age_recipient:  ageRecipient.trim(),
                    backup_s3_enabled:     s3Enabled ? 'true' : 'false',
                    backup_s3_bucket:      s3Bucket.trim(),
                    backup_s3_endpoint:    s3Endpoint.trim(),
                    backup_s3_region:      s3Region.trim(),
                    backup_s3_access_key:  s3AccessKey.trim(),
                    backup_s3_secret_key:  s3SecretKey.trim(),
                },
            } as Parameters<typeof systemApi.updateSettings>[0]);
            toast.success(t('backup.saved'));
            onSaved?.();
        } catch (e: unknown) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };

    const err = (m?: string) => m ? <p className="mt-1 flex items-center gap-1 text-xs text-destructive" role="alert"><AlertCircle size={16} aria-hidden />{m}</p> : null;

    return (
        <div className="space-y-6">
            <SettingsCard title={t('backup.title')} description={t('backup.desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void handleSave()} onReset={() => seed(initial)} />}>
                <div className="divide-y">
                    <SettingsField id="bk-enabled" label={t('backup.auto')} help={t('backup.auto_off')}>
                        <div className="flex items-center gap-3">
                            <Switch id="bk-enabled" checked={enabled} onCheckedChange={setEnabled} />
                            <StatusBadge tone={enabled ? 'good' : 'neutral'}>{enabled ? t('backup.enabled') : t('backup.disabled')}</StatusBadge>
                        </div>
                    </SettingsField>
                    {enabled && (
                        <>
                            <SettingsField id="bk-preset" label={t('backup.schedule')} help={preset === 'custom' ? t('settingsUx.backup.cron_help') : `Cron: ${preset}`}>
                                <div className="space-y-2">
                                    <NativeSelect id="bk-preset" value={preset}
                                        onChange={e => setPreset(e.target.value)}
                                        className="w-full max-w-sm">
                                        {SCHEDULES.map(s => <option key={s.value} value={s.value}>{t(s.label)}</option>)}
                                    </NativeSelect>
                                    {preset === 'custom' && (
                                        <Input value={customCron} onChange={e => setCustomCron(e.target.value)} aria-label={t('backup.sched_custom')}
                                            placeholder="0 3 * * *" className="max-w-sm font-mono text-xs" aria-invalid={!!errCron} />
                                    )}
                                    {err(errCron)}
                                </div>
                            </SettingsField>
                            <SettingsField id="bk-retention" label={t('backup.retention')} help={t('backup.retention_hint')}>
                                <Input id="bk-retention" type="number" min={1} max={3650} className="max-w-[10rem]"
                                    value={retention} onChange={e => setRetention(e.target.value)} aria-invalid={!!errRetention} />
                                {err(errRetention)}
                            </SettingsField>
                            <SettingsField id="bk-age" label={t('backup.encryption')}
                                help={<><Trans i18nKey="backup.encryption_hint" components={{ code: <code /> }} /> {t('backup.encryption_empty')}</>}>
                                <Input id="bk-age" value={ageRecipient} onChange={e => setAgeRecipient(e.target.value)}
                                    placeholder="age1..." className="font-mono text-xs" />
                            </SettingsField>
                            <SettingsField id="bk-s3" label={t('backup.offsite')} help={<Trans i18nKey="backup.offsite_hint" components={{ code: <code /> }} />}>
                                <div className="space-y-3">
                                    <Switch id="bk-s3" checked={s3Enabled} onCheckedChange={setS3Enabled} />
                                    {s3Enabled && (
                                        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                                            <div className="grid gap-1">
                                                <Label htmlFor="bk-bucket" className="text-xs">{t('backup.bucket')}</Label>
                                                <Input id="bk-bucket" value={s3Bucket} onChange={e => setS3Bucket(e.target.value)}
                                                    placeholder="my-openedge-backups" className="text-xs" aria-invalid={!!errBucket} />
                                                {err(errBucket)}
                                            </div>
                                            <div className="grid gap-1">
                                                <Label htmlFor="bk-region" className="text-xs">{t('backup.region')}</Label>
                                                <Input id="bk-region" value={s3Region} onChange={e => setS3Region(e.target.value)}
                                                    placeholder="us-east-1" className="text-xs" />
                                            </div>
                                            <div className="grid gap-1 md:col-span-2">
                                                <Label htmlFor="bk-endpoint" className="text-xs">{t('backup.endpoint')}</Label>
                                                <Input id="bk-endpoint" value={s3Endpoint} onChange={e => setS3Endpoint(e.target.value)}
                                                    placeholder="http://minio:9000" className="text-xs" />
                                            </div>
                                            <div className="grid gap-1">
                                                <Label htmlFor="bk-ak" className="text-xs">{t('backup.access_key')}</Label>
                                                <Input id="bk-ak" value={s3AccessKey} onChange={e => setS3AccessKey(e.target.value)}
                                                    placeholder="AKIA..." className="font-mono text-xs" />
                                            </div>
                                            <div className="grid gap-1">
                                                <Label htmlFor="bk-sk" className="text-xs">{t('backup.secret_key')}</Label>
                                                <Input id="bk-sk" type="password" value={s3SecretKey}
                                                    onChange={e => setS3SecretKey(e.target.value)}
                                                    placeholder="••••••••" className="font-mono text-xs" />
                                            </div>
                                        </div>
                                    )}
                                </div>
                            </SettingsField>
                        </>
                    )}
                </div>
                <p className="mt-3 text-xs text-muted-foreground">
                    {t('backup.restart_hint')}{' '}<code>docker compose restart backup</code>
                </p>
            </SettingsCard>

            <SettingsCard title={t('backup.run_now')} description={t('settingsUx.backup.run_desc')}>
                <Button variant="outline" onClick={() => void handleRunNow()} disabled={saving || running || dirty}>
                    {running ? <Loader2 size={16} className="mr-2 animate-spin" /> : <PlayCircle size={16} className="mr-2" />}
                    {running ? t('backup.running') : t('backup.run_now')}
                </Button>
                {dirty && <p className="mt-2 text-xs text-muted-foreground">{t('settingsUx.backup.save_first')}</p>}
            </SettingsCard>

            {/* Audit log */}
            <div className="overflow-hidden rounded-lg border bg-card">
                <button type="button" onClick={toggleAudit} aria-expanded={showAudit}
                    className="flex w-full items-center justify-between px-4 py-3 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground">
                    <span>{t('backup.audit')}</span>
                    {showAudit ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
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
                                    <p className="truncate text-muted-foreground">{e.details}</p>
                                </div>
                                <div className="shrink-0 text-right text-muted-foreground">
                                    <p>{e.user_email || t('backup.by_system')}</p>
                                    <p>{new Date(e.created_at).toLocaleString(i18n.language)}</p>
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
