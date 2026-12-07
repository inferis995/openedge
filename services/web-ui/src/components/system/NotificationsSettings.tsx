import { useMemo, useState, type ReactNode } from 'react';
import { AlertCircle, CheckCircle2, Eye, EyeOff, Loader2, Mail, MessageCircle, Send, AlertTriangle } from 'lucide-react';
import { toast } from 'sonner';

import { systemApi, NotificationSettings as NS, NotificationTestResult } from '@/api/system';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { StatusBadge } from '@/components/ui/status-badge';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { showApiError } from '@/lib/api-error-handler';
import { Trans, useTranslation } from 'react-i18next';

// One panel per channel + one for the shared filters. The component
// owns its own state and save/test logic so SystemPage doesn't grow
// another 200 lines of fields.

const SEVERITIES = [
    { value: 'low',      label: 'notificationsSettings.sev_low' },
    { value: 'medium',   label: 'notificationsSettings.sev_medium' },
    { value: 'high',     label: 'notificationsSettings.sev_high' },
    { value: 'critical', label: 'notificationsSettings.sev_critical' },
];

const isTrue = (v: string | undefined): boolean => v === 'true';

// SecretInput renders a password-style field with a show/hide toggle and
// a clear "stored — leave blank to keep" placeholder so the operator
// knows their existing credential is still in the DB.
const SecretInput = ({
    id, value, onChange, placeholder, autoComplete,
}: { id: string; value: string; onChange: (v: string) => void; placeholder?: string; autoComplete?: string }) => {
    const { t } = useTranslation();
    const [visible, setVisible] = useState(false);
    return (
        <div className="relative">
            <Input
                id={id}
                type={visible ? 'text' : 'password'}
                value={value}
                onChange={(e) => onChange(e.target.value)}
                placeholder={placeholder ?? t('notificationsSettings.secret_ph')}
                autoComplete={autoComplete ?? 'new-password'}
                className="pr-10"
            />
            <button
                type="button"
                onClick={() => setVisible((v) => !v)}
                className="absolute right-2 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                aria-label={visible ? t('notificationsSettings.hide') : t('notificationsSettings.show')}
            >
                {visible ? <EyeOff size={16} /> : <Eye size={16} />}
            </button>
        </div>
    );
};

interface Props {
    /** Initial values loaded by the parent (typically from getSettings).
     *  Keys not present are filled with sensible defaults below. */
    initial?: NS;
    /** Called when the operator saves successfully — used by the parent
     *  to refresh its own copy of the settings. */
    onSaved?: () => void;
}

const NotificationsSettings = ({ initial, onSaved }: Props) => {
    const { t } = useTranslation();
    // ── Form state ──────────────────────────────────────────────────────
    const [emailEnabled, setEmailEnabled] = useState(false);
    const [emailHost, setEmailHost] = useState('');
    const [emailPort, setEmailPort] = useState('587');
    const [emailUseTLS, setEmailUseTLS] = useState(false);
    const [emailUser, setEmailUser] = useState('');
    const [emailPassword, setEmailPassword] = useState(''); // stays empty unless operator edits
    const [emailFrom, setEmailFrom] = useState('');
    const [emailTo, setEmailTo] = useState('');

    const [tgEnabled, setTgEnabled] = useState(false);
    const [tgToken, setTgToken] = useState('');
    const [tgChatID, setTgChatID] = useState('');

    // Slack
    const [slackEnabled, setSlackEnabled] = useState(false);
    const [slackWebhookUrl, setSlackWebhookUrl] = useState('');

    // Microsoft Teams
    const [teamsEnabled, setTeamsEnabled] = useState(false);
    const [teamsWebhookUrl, setTeamsWebhookUrl] = useState('');

    // PagerDuty
    const [pdEnabled, setPdEnabled] = useState(false);
    const [pdRoutingKey, setPdRoutingKey] = useState('');

    const [minSeverity, setMinSeverity] = useState('medium');
    const [onCleared, setOnCleared] = useState(false);
    const [rateLimit, setRateLimit] = useState('60');

    const [saving, setSaving] = useState(false);
    const [testing, setTesting] = useState(false);
    const [testResult, setTestResult] = useState<NotificationTestResult | null>(null);

    // The form as the server has it, to tell what changed.
    const formOf = (v?: NS) => JSON.stringify([
        isTrue(v?.notif_email_enabled), v?.notif_email_smtp_host ?? '', v?.notif_email_smtp_port ?? '587',
        isTrue(v?.notif_email_use_tls), v?.notif_email_username ?? '', v?.notif_email_from ?? '', v?.notif_email_to ?? '',
        isTrue(v?.notif_telegram_enabled), v?.notif_telegram_chat_id ?? '',
        isTrue(v?.notif_slack_enabled), v?.notif_slack_webhook_url ?? '',
        isTrue(v?.notif_teams_enabled), v?.notif_teams_webhook_url ?? '',
        isTrue(v?.notif_pagerduty_enabled),
        v?.notif_min_severity ?? 'medium', isTrue(v?.notif_on_cleared), v?.notif_rate_limit_per_min ?? '60',
    ]);
    const current = JSON.stringify([
        emailEnabled, emailHost, emailPort, emailUseTLS, emailUser, emailFrom, emailTo,
        tgEnabled, tgChatID, slackEnabled, slackWebhookUrl, teamsEnabled, teamsWebhookUrl, pdEnabled,
        minSeverity, onCleared, rateLimit,
    ]);
    // A secret typed in is a change too (the stored ones are never sent back).
    const dirty = current !== formOf(initial) || emailPassword !== '' || tgToken !== '' || pdRoutingKey !== '';

    // Seed the form when initial settings arrive (or change after a save).
    // Adjusted during render rather than in an effect, so the stale form is never painted.
    const [seededFrom, setSeededFrom] = useState<{ v: Props['initial'] } | null>(null);
    const seed = (initial: Props['initial']) => {
        {
            setEmailPassword('');
            setTgToken('');
            setEmailEnabled(isTrue(initial?.notif_email_enabled));
            setEmailHost(initial?.notif_email_smtp_host ?? '');
            setEmailPort(initial?.notif_email_smtp_port ?? '587');
            setEmailUseTLS(isTrue(initial?.notif_email_use_tls));
            setEmailUser(initial?.notif_email_username ?? '');
            // password stays blank — the server returned '' for masking
            setEmailFrom(initial?.notif_email_from ?? '');
            setEmailTo(initial?.notif_email_to ?? '');

            setTgEnabled(isTrue(initial?.notif_telegram_enabled));
            setTgChatID(initial?.notif_telegram_chat_id ?? '');

            setSlackEnabled(isTrue(initial?.notif_slack_enabled));
            setSlackWebhookUrl(initial?.notif_slack_webhook_url ?? '');

            setTeamsEnabled(isTrue(initial?.notif_teams_enabled));
            setTeamsWebhookUrl(initial?.notif_teams_webhook_url ?? '');

            setPdEnabled(isTrue(initial?.notif_pagerduty_enabled));
            // routing key stays blank — masked on server
            setPdRoutingKey('');

            setMinSeverity(initial?.notif_min_severity ?? 'medium');
            setOnCleared(isTrue(initial?.notif_on_cleared));
            setRateLimit(initial?.notif_rate_limit_per_min ?? '60');
        }
    };
    if (seededFrom === null || seededFrom.v !== initial) {
        setSeededFrom({ v: initial });
        seed(initial);
    }
    const reset = () => seed(initial);

    // ── Validation ──────────────────────────────────────────────────────
    const emailErrors = useMemo(() => {
        if (!emailEnabled) return [] as string[];
        const errs: string[] = [];
        if (!emailHost.trim()) errs.push(t('notificationsSettings.err_host'));
        const port = parseInt(emailPort, 10);
        if (isNaN(port) || port < 1 || port > 65535) errs.push(t('notificationsSettings.err_port'));
        if (!emailFrom.trim()) errs.push(t('notificationsSettings.err_from'));
        if (!emailTo.trim()) errs.push(t('notificationsSettings.err_to'));
        return errs;
    }, [emailEnabled, emailHost, emailPort, emailFrom, emailTo, t]);

    const tgErrors = useMemo(() => {
        if (!tgEnabled) return [] as string[];
        const errs: string[] = [];
        if (!tgChatID.trim()) errs.push(t('notificationsSettings.err_chat'));
        return errs;
    }, [tgEnabled, tgChatID, t]);

    const slackErrors = useMemo(() => {
        if (!slackEnabled) return [] as string[];
        if (!slackWebhookUrl.trim()) return [t('notificationsSettings.err_webhook')];
        return [];
    }, [slackEnabled, slackWebhookUrl, t]);

    const teamsErrors = useMemo(() => {
        if (!teamsEnabled) return [] as string[];
        if (!teamsWebhookUrl.trim()) return [t('notificationsSettings.err_webhook')];
        return [];
    }, [teamsEnabled, teamsWebhookUrl, t]);

    const rateN = Number(rateLimit);
    const rateError = !Number.isInteger(rateN) || rateN < 1 || rateN > 1000 ? t('settingsUx.notif.err_rate') : undefined;
    const valid = emailErrors.length === 0 && tgErrors.length === 0 &&
        slackErrors.length === 0 && teamsErrors.length === 0 && !rateError;

    // ── Save ────────────────────────────────────────────────────────────
    const handleSave = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            const payload = {
                notif_email_enabled: emailEnabled ? 'true' : 'false',
                notif_email_smtp_host: emailHost.trim(),
                notif_email_smtp_port: emailPort.trim(),
                notif_email_use_tls: emailUseTLS ? 'true' : 'false',
                notif_email_username: emailUser,
                notif_email_password: emailPassword,
                notif_email_from: emailFrom.trim(),
                notif_email_to: emailTo.trim(),

                notif_telegram_enabled: tgEnabled ? 'true' : 'false',
                notif_telegram_bot_token: tgToken,
                notif_telegram_chat_id: tgChatID.trim(),

                notif_slack_enabled: slackEnabled ? 'true' : 'false',
                notif_slack_webhook_url: slackWebhookUrl.trim(),

                notif_teams_enabled: teamsEnabled ? 'true' : 'false',
                notif_teams_webhook_url: teamsWebhookUrl.trim(),

                notif_pagerduty_enabled: pdEnabled ? 'true' : 'false',
                notif_pagerduty_routing_key: pdRoutingKey,

                notif_min_severity: minSeverity,
                notif_on_cleared: onCleared ? 'true' : 'false',
                notif_rate_limit_per_min: rateLimit,
            } as NS;
            await systemApi.updateNotifications(payload);
            toast.success(t('notificationsSettings.saved'));
            setEmailPassword('');
            setTgToken('');
            setPdRoutingKey('');
            onSaved?.();
        } catch (e: unknown) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };

    // ── Test ────────────────────────────────────────────────────────────
    const handleTest = async () => {
        setTesting(true);
        setTestResult(null);
        try {
            const r = await systemApi.testNotifications();
            setTestResult(r);
        } catch (e: unknown) {
            setTestResult({ ok: false, errors: [(e as Error)?.message ?? t('notificationsSettings.request_failed')] });
        } finally {
            setTesting(false);
        }
    };

    // ── Render ──────────────────────────────────────────────────────────
    const anyChannel = emailEnabled || tgEnabled || slackEnabled || teamsEnabled || pdEnabled;
    const errorFor = (errs: string[], text: string) => (errs.includes(text) ? text : undefined);
    return (
        <div className="space-y-6">
            <SettingsCard title={t('notificationsSettings.rules')} description={t('notificationsSettings.desc')}>
                <div className="divide-y">
                    <SettingsField id="ns-severity" label={t('notificationsSettings.min_severity')} help={t('notificationsSettings.min_severity_hint')}>
                        <select
                            id="ns-severity"
                            value={minSeverity}
                            onChange={(e) => setMinSeverity(e.target.value)}
                            className="flex h-10 w-full max-w-xs rounded-md border border-input bg-background px-3 py-2 text-sm"
                        >
                            {SEVERITIES.map((s) => <option key={s.value} value={s.value}>{t(s.label)}</option>)}
                        </select>
                    </SettingsField>
                    <SettingsField id="ns-rate" label={t('notificationsSettings.rate')} help={t('notificationsSettings.rate_hint')}>
                        <Input id="ns-rate" type="number" min={1} max={1000} className="max-w-[10rem]"
                            value={rateLimit} onChange={(e) => setRateLimit(e.target.value)} aria-invalid={!!rateError} />
                        <FieldError>{rateError}</FieldError>
                    </SettingsField>
                    <SettingsField id="ns-cleared" label={t('notificationsSettings.on_cleared')} help={onCleared ? t('notificationsSettings.on_cleared_on') : t('notificationsSettings.on_cleared_off')}>
                        <Switch id="ns-cleared" checked={onCleared} onCheckedChange={setOnCleared} />
                    </SettingsField>
                </div>
            </SettingsCard>

            <section className="space-y-3">
                <div>
                    <h2 className="text-base font-semibold">{t('settingsUx.notif.channels_title')}</h2>
                    <p className="text-sm text-muted-foreground">{t('settingsUx.notif.channels_desc')}</p>
                </div>

                <ChannelSection icon={<Mail size={16} aria-hidden />} title={t('notificationsSettings.email')} enabled={emailEnabled} onToggle={setEmailEnabled}>
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                        <Field id="em-host" label={t('notificationsSettings.smtp_host')} error={errorFor(emailErrors, t('notificationsSettings.err_host'))}>
                            <Input id="em-host" value={emailHost} onChange={(e) => setEmailHost(e.target.value)} placeholder="smtp.gmail.com" />
                        </Field>
                        <Field id="em-port" label={t('notificationsSettings.port')} error={errorFor(emailErrors, t('notificationsSettings.err_port'))}>
                            <Input id="em-port" type="number" value={emailPort} onChange={(e) => setEmailPort(e.target.value)} placeholder="587" />
                        </Field>
                        <Field id="em-user" label={t('notificationsSettings.username')}>
                            <Input id="em-user" value={emailUser} onChange={(e) => setEmailUser(e.target.value)}
                                placeholder={t('notificationsSettings.email_ph')} autoComplete="username" />
                        </Field>
                        <Field id="em-pass" label={t('notificationsSettings.password')}
                            help={<Trans i18nKey="notificationsSettings.gmail_hint"
                                components={{ link: <a className="underline" href="https://myaccount.google.com/apppasswords" target="_blank" rel="noreferrer" /> }} />}>
                            <SecretInput id="em-pass" value={emailPassword} onChange={setEmailPassword} autoComplete="new-password" />
                        </Field>
                        <Field id="em-from" label={t('notificationsSettings.from')} error={errorFor(emailErrors, t('notificationsSettings.err_from'))}>
                            <Input id="em-from" value={emailFrom} onChange={(e) => setEmailFrom(e.target.value)} placeholder={t('notificationsSettings.email_ph')} />
                        </Field>
                        <Field id="em-to" label={t('notificationsSettings.to')} error={errorFor(emailErrors, t('notificationsSettings.err_to'))}>
                            <Input id="em-to" value={emailTo} onChange={(e) => setEmailTo(e.target.value)} placeholder={t('notificationsSettings.to_ph')} />
                        </Field>
                        <div className="flex items-start gap-3 md:col-span-2">
                            <Switch id="em-tls" checked={emailUseTLS} onCheckedChange={setEmailUseTLS} />
                            <div>
                                <Label htmlFor="em-tls" className="text-sm">{t('notificationsSettings.tls')}</Label>
                                <p className="text-xs text-muted-foreground">{t('notificationsSettings.tls_hint')}</p>
                            </div>
                        </div>
                    </div>
                </ChannelSection>

                <ChannelSection icon={<MessageCircle size={16} aria-hidden />} title="Telegram" enabled={tgEnabled} onToggle={setTgEnabled}>
                    <div className="space-y-4">
                        <div className="rounded-md bg-muted/40 p-3 text-xs leading-relaxed text-muted-foreground">
                            <Trans
                                i18nKey="notificationsSettings.tg_setup"
                                values={{ url: 'https://api.telegram.org/bot<TOKEN>/getUpdates' }}
                                components={{ b: <strong />, code: <code />, link: <a className="underline" href="https://t.me/BotFather" target="_blank" rel="noreferrer" /> }}
                            />
                        </div>
                        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                            <Field id="tg-token" label={t('notificationsSettings.bot_token')}>
                                <SecretInput id="tg-token" value={tgToken} onChange={setTgToken} placeholder={t('notificationsSettings.secret_ph')} />
                            </Field>
                            <Field id="tg-chat" label={t('notificationsSettings.chat_id')} error={tgErrors[0]}>
                                <Input id="tg-chat" value={tgChatID} onChange={(e) => setTgChatID(e.target.value)} placeholder={t('notificationsSettings.chat_ph')} />
                            </Field>
                        </div>
                    </div>
                </ChannelSection>

                <ChannelSection icon={<SlackLogo />} title="Slack" enabled={slackEnabled} onToggle={setSlackEnabled}>
                    <div className="space-y-4">
                        <p className="rounded-md bg-muted/40 p-3 text-xs leading-relaxed text-muted-foreground">
                            <strong>{t('notificationsSettings.setup')}</strong> {t('notificationsSettings.slack_setup')}
                        </p>
                        <Field id="slack-url" label={t('notificationsSettings.webhook_url')} error={slackErrors[0]}>
                            <Input id="slack-url" value={slackWebhookUrl} onChange={(e) => setSlackWebhookUrl(e.target.value)}
                                placeholder="https://hooks.slack.com/services/T.../B.../..." />
                        </Field>
                    </div>
                </ChannelSection>

                <ChannelSection icon={<TeamsLogo />} title="Microsoft Teams" enabled={teamsEnabled} onToggle={setTeamsEnabled}>
                    <div className="space-y-4">
                        <p className="rounded-md bg-muted/40 p-3 text-xs leading-relaxed text-muted-foreground">
                            <strong>{t('notificationsSettings.setup')}</strong> {t('notificationsSettings.teams_setup')}
                        </p>
                        <Field id="teams-url" label={t('notificationsSettings.webhook_url')} error={teamsErrors[0]}>
                            <Input id="teams-url" value={teamsWebhookUrl} onChange={(e) => setTeamsWebhookUrl(e.target.value)}
                                placeholder="https://yourorg.webhook.office.com/webhookb2/..." />
                        </Field>
                    </div>
                </ChannelSection>

                <ChannelSection icon={<AlertTriangle size={16} aria-hidden />} title="PagerDuty" enabled={pdEnabled} onToggle={setPdEnabled}>
                    <div className="space-y-4">
                        <p className="rounded-md bg-muted/40 p-3 text-xs leading-relaxed text-muted-foreground">
                            <strong>{t('notificationsSettings.setup')}</strong> {t('notificationsSettings.pd_setup')}
                        </p>
                        <Field id="pd-key" label={t('notificationsSettings.pd_key')}>
                            <SecretInput id="pd-key" value={pdRoutingKey} onChange={setPdRoutingKey} placeholder={t('notificationsSettings.secret_ph')} />
                        </Field>
                    </div>
                </ChannelSection>
            </section>

            {/* ── Try it ───────────────────────────────────────── */}
            <SettingsCard title={t('settingsUx.notif.test_title')} description={dirty ? t('settingsUx.notif.test_save_first') : t('settingsUx.notif.test_desc')}>
                <div className="space-y-3">
                    <Button variant="outline" onClick={handleTest} disabled={testing || dirty || !anyChannel}>
                        {testing
                            ? <><Loader2 size={16} className="mr-2 animate-spin" /> {t('notificationsSettings.sending')}</>
                            : <><Send size={16} className="mr-2" /> {t('notificationsSettings.send_test')}</>}
                    </Button>
                    {testResult && (
                        <div role="status" className={`rounded-md border p-3 text-sm ${testResult.ok
                            ? 'border-status-good/30 bg-status-good/5 text-status-good'
                            : 'border-status-critical/30 bg-status-critical/5'}`}>
                            {testResult.ok ? (
                                <div className="flex items-center gap-2"><CheckCircle2 size={16} /> {t('notificationsSettings.test_ok')}</div>
                            ) : (
                                <div className="space-y-1">
                                    <div className="flex items-center gap-2 font-medium text-status-critical">
                                        <AlertCircle size={16} /> {t('notificationsSettings.test_failed')}
                                    </div>
                                    <ul className="list-inside list-disc text-xs">
                                        {testResult.errors.map((e, i) => <li key={i}>{e}</li>)}
                                    </ul>
                                </div>
                            )}
                        </div>
                    )}
                </div>
            </SettingsCard>

            {/* Follows the page while there is something to save. */}
            <div className={dirty ? "sticky bottom-0 z-10 rounded-lg border bg-card/95 px-4 py-3 shadow-sm backdrop-blur supports-[backdrop-filter]:bg-card/80" : "rounded-lg border bg-card px-4 py-3"}>
                <SaveBar dirty={dirty} saving={saving} valid={valid} onSave={() => void handleSave()} onReset={reset} />
            </div>
        </div>
    );
};

/** A label, the control, and the message under it: the error if any, else the help. */
function Field({ id, label, help, error, children }: { id: string; label: string; help?: ReactNode; error?: string; children: ReactNode }) {
    return (
        <div className="grid gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            {children}
            {error ? <FieldError>{error}</FieldError> : help ? <p className="text-xs text-muted-foreground">{help}</p> : null}
        </div>
    );
}

function FieldError({ children }: { children?: ReactNode }) {
    if (!children) return null;
    return <p className="flex items-center gap-1 text-xs text-destructive" role="alert"><AlertCircle size={12} aria-hidden />{children}</p>;
}

/** One channel: its switch in the header, its fields only when it is on. */
function ChannelSection({ icon, title, enabled, onToggle, children }: {
    icon: ReactNode; title: string; enabled: boolean; onToggle: (v: boolean) => void; children: ReactNode;
}) {
    const { t } = useTranslation();
    const id = `ch-${title.toLowerCase().replace(/\W+/g, '-')}`;
    return (
        <section className="rounded-lg border bg-card" aria-labelledby={`${id}-title`}>
            <header className="flex items-center justify-between gap-3 px-4 py-3 sm:px-5">
                <div className="flex items-center gap-2.5">
                    <span className="flex size-8 items-center justify-center rounded-md border bg-muted/50">{icon}</span>
                    <h3 id={`${id}-title`} className="text-sm font-semibold">{title}</h3>
                    <StatusBadge tone={enabled ? 'good' : 'neutral'}>{enabled ? t('settingsUx.on') : t('settingsUx.off')}</StatusBadge>
                </div>
                <Switch checked={enabled} onCheckedChange={onToggle} aria-label={title} />
            </header>
            {enabled && <div className="border-t px-4 py-4 sm:px-5">{children}</div>}
        </section>
    );
}

function SlackLogo() {
    return (
        <svg className="h-4 w-4" viewBox="0 0 122.8 122.8" fill="none" aria-hidden>
            <path d="M25.8 77.6c0 7.1-5.8 12.9-12.9 12.9S0 84.7 0 77.6s5.8-12.9 12.9-12.9h12.9v12.9z" fill="#E01E5A"/>
            <path d="M32.3 77.6c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9v32.3c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V77.6z" fill="#E01E5A"/>
            <path d="M45.2 25.8c-7.1 0-12.9-5.8-12.9-12.9S38.1 0 45.2 0s12.9 5.8 12.9 12.9v12.9H45.2z" fill="#36C5F0"/>
            <path d="M45.2 32.3c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H12.9C5.8 58.1 0 52.3 0 45.2s5.8-12.9 12.9-12.9H45.2z" fill="#36C5F0"/>
            <path d="M97 45.2c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9-5.8 12.9-12.9 12.9H97V45.2z" fill="#2EB67D"/>
            <path d="M90.5 45.2c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V12.9C64.7 5.8 70.5 0 77.6 0s12.9 5.8 12.9 12.9v32.3z" fill="#2EB67D"/>
            <path d="M77.6 97c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9-12.9-5.8-12.9-12.9V97h12.9z" fill="#ECB22E"/>
            <path d="M77.6 90.5c-7.1 0-12.9-5.8-12.9-12.9s5.8-12.9 12.9-12.9h32.3c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H77.6z" fill="#ECB22E"/>
        </svg>
    );
}

function TeamsLogo() {
    return (
        <svg className="h-4 w-4" viewBox="0 0 23 23" aria-hidden>
            <path fill="#5059C9" d="M13 7.5h5v5.5a4 4 0 0 1-4 4h-1v-9.5z"/>
            <path fill="#7B83EB" d="M15 7.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z"/>
            <path fill="#4B53BC" d="M15.5 7.5h-5v5.57A4.5 4.5 0 0 0 15 17.5h.5V7.5z"/>
            <path fill="#7B83EB" d="M11 12.5V8a.5.5 0 0 1 .5-.5h4.5v6a4.5 4.5 0 0 1-4.5 4.5 4.5 4.5 0 0 1-4.5-4.5V8a.5.5 0 0 1 .5-.5h3.5z"/>
            <rect fill="#5059C9" x="3" y="7.5" width="9" height="9" rx="4.5"/>
        </svg>
    );
}

export default NotificationsSettings;
