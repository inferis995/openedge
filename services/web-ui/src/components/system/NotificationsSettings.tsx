import { useMemo, useState, type ReactNode } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { systemApi, NotificationSettings as NS, NotificationTestResult } from '@/api/system';
import { AlertCircle, CheckCircle2, Loader2, Mail, Send, Siren } from '@/components/icons';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { showApiError } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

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
    // A stored secret never comes back from the server: the field is empty either way.
    const keep = t('notificationsSettings.secret_hint');
    return (
        <div className="space-y-6">
            <SettingsCard title={t('settingsUx.notif.channels_title')} description={t('settingsUx.notif.channels_desc')}>
                <div className="divide-y">
                    <Channel icon={<Mail className="text-muted-foreground" />} title={t('notificationsSettings.email')} enabled={emailEnabled} onToggle={setEmailEnabled}>
                        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                            <Field htmlFor="em-host" label={t('notificationsSettings.smtp_host')} error={errorFor(emailErrors, t('notificationsSettings.err_host'))}>
                                <Input id="em-host" value={emailHost} onChange={(e) => setEmailHost(e.target.value)} placeholder="smtp.gmail.com" />
                            </Field>
                            <Field htmlFor="em-port" label={t('notificationsSettings.port')} error={errorFor(emailErrors, t('notificationsSettings.err_port'))}>
                                <Input id="em-port" type="number" className="max-w-32" value={emailPort} onChange={(e) => setEmailPort(e.target.value)} placeholder="587" />
                            </Field>
                            <Field htmlFor="em-user" label={t('notificationsSettings.username')}>
                                <Input id="em-user" value={emailUser} onChange={(e) => setEmailUser(e.target.value)}
                                    placeholder={t('notificationsSettings.email_ph')} autoComplete="username" />
                            </Field>
                            <Field htmlFor="em-pass" label={t('notificationsSettings.password')}
                                hint={<>{keep} <Trans i18nKey="notificationsSettings.gmail_hint"
                                    components={{ ext: <ExternalLink href="https://myaccount.google.com/apppasswords" /> }} /></>}>
                                <PasswordInput id="em-pass" value={emailPassword} onChange={(e) => setEmailPassword(e.target.value)} autoComplete="new-password" />
                            </Field>
                            <Field htmlFor="em-from" label={t('notificationsSettings.from')} error={errorFor(emailErrors, t('notificationsSettings.err_from'))}>
                                <Input id="em-from" value={emailFrom} onChange={(e) => setEmailFrom(e.target.value)} placeholder={t('notificationsSettings.email_ph')} />
                            </Field>
                            <Field htmlFor="em-to" label={t('notificationsSettings.to')} hint={t('notificationsSettings.to_hint')} error={errorFor(emailErrors, t('notificationsSettings.err_to'))}>
                                <Input id="em-to" value={emailTo} onChange={(e) => setEmailTo(e.target.value)} placeholder={t('notificationsSettings.to_ph')} />
                            </Field>
                            <div className="flex items-start gap-3 md:col-span-2">
                                <Switch id="em-tls" checked={emailUseTLS} onCheckedChange={setEmailUseTLS} />
                                <div className="space-y-0.5">
                                    <Label htmlFor="em-tls">{t('notificationsSettings.tls')}</Label>
                                    <p className="text-xs text-muted-foreground">{t('notificationsSettings.tls_hint')}</p>
                                </div>
                            </div>
                        </div>
                    </Channel>

                    <Channel icon={<TelegramLogo />} title="Telegram" enabled={tgEnabled} onToggle={setTgEnabled}
                        setup={<Trans
                            i18nKey="notificationsSettings.tg_setup"
                            values={{ url: 'https://api.telegram.org/bot<TOKEN>/getUpdates' }}
                            components={{ code: <code className="font-mono text-xs text-foreground [overflow-wrap:anywhere]" />, ext: <ExternalLink href="https://t.me/BotFather" /> }}
                        />}>
                        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                            <Field htmlFor="tg-token" label={t('notificationsSettings.bot_token')} hint={keep}>
                                <PasswordInput id="tg-token" value={tgToken} onChange={(e) => setTgToken(e.target.value)} autoComplete="new-password" />
                            </Field>
                            <Field htmlFor="tg-chat" label={t('notificationsSettings.chat_id')} error={tgErrors[0]}>
                                <Input id="tg-chat" value={tgChatID} onChange={(e) => setTgChatID(e.target.value)} placeholder={t('notificationsSettings.chat_ph')} />
                            </Field>
                        </div>
                    </Channel>

                    <Channel icon={<SlackLogo />} title="Slack" enabled={slackEnabled} onToggle={setSlackEnabled} setup={t('notificationsSettings.slack_setup')}>
                        <Field htmlFor="slack-url" label={t('notificationsSettings.webhook_url')} error={slackErrors[0]}>
                            <Input id="slack-url" value={slackWebhookUrl} onChange={(e) => setSlackWebhookUrl(e.target.value)}
                                placeholder="https://hooks.slack.com/services/T.../B.../..." />
                        </Field>
                    </Channel>

                    <Channel icon={<TeamsLogo />} title="Microsoft Teams" enabled={teamsEnabled} onToggle={setTeamsEnabled} setup={t('notificationsSettings.teams_setup')}>
                        <Field htmlFor="teams-url" label={t('notificationsSettings.webhook_url')} error={teamsErrors[0]}>
                            <Input id="teams-url" value={teamsWebhookUrl} onChange={(e) => setTeamsWebhookUrl(e.target.value)}
                                placeholder="https://yourorg.webhook.office.com/webhookb2/..." />
                        </Field>
                    </Channel>

                    <Channel icon={<Siren className="text-muted-foreground" />} title="PagerDuty" enabled={pdEnabled} onToggle={setPdEnabled} setup={t('notificationsSettings.pd_setup')}>
                        <Field htmlFor="pd-key" label={t('notificationsSettings.pd_key')} hint={keep}>
                            <PasswordInput id="pd-key" value={pdRoutingKey} onChange={(e) => setPdRoutingKey(e.target.value)} autoComplete="new-password" />
                        </Field>
                    </Channel>
                </div>
            </SettingsCard>

            <SettingsCard title={t('notificationsSettings.rules')} description={t('settingsUx.notif.rules_desc')}>
                <div className="divide-y">
                    <SettingsField id="ns-severity" label={t('notificationsSettings.min_severity')} help={t('notificationsSettings.min_severity_hint')}>
                        <NativeSelect id="ns-severity" value={minSeverity} onChange={(e) => setMinSeverity(e.target.value)} className="w-full max-w-xs">
                            {SEVERITIES.map((s) => <option key={s.value} value={s.value}>{t(s.label)}</option>)}
                        </NativeSelect>
                    </SettingsField>
                    <SettingsField id="ns-rate" label={t('notificationsSettings.rate')} help={t('notificationsSettings.rate_hint')}>
                        <Input id="ns-rate" type="number" min={1} max={1000} className="max-w-32"
                            value={rateLimit} onChange={(e) => setRateLimit(e.target.value)} aria-invalid={!!rateError} />
                        {rateError && <p role="alert" className="mt-1.5 text-xs font-medium text-status-critical">{rateError}</p>}
                    </SettingsField>
                    <SettingsField id="ns-cleared" label={t('notificationsSettings.on_cleared')} help={onCleared ? t('notificationsSettings.on_cleared_on') : t('notificationsSettings.on_cleared_off')}>
                        <Switch id="ns-cleared" checked={onCleared} onCheckedChange={setOnCleared} />
                    </SettingsField>
                </div>
            </SettingsCard>

            {/* Follows the page while there is something to save. */}
            <div className={cn('rounded-lg border bg-card px-4 py-3 sm:px-5', dirty && 'sticky bottom-0 z-10 shadow-md')}>
                <SaveBar dirty={dirty} saving={saving} valid={valid} onSave={() => void handleSave()} onReset={reset} />
            </div>

            <SettingsCard title={t('settingsUx.notif.test_title')}
                description={dirty ? t('settingsUx.notif.test_save_first') : anyChannel ? t('settingsUx.notif.test_desc') : t('settingsUx.notif.test_no_channel')}
                actions={
                    <Button variant="outline" onClick={handleTest} disabled={testing || dirty || !anyChannel}>
                        {testing ? <Loader2 className="animate-spin" /> : <Send />}
                        {t(testing ? 'notificationsSettings.sending' : 'notificationsSettings.send_test')}
                    </Button>
                }>
                {testResult && (testResult.ok ? (
                    <Alert variant="success"><CheckCircle2 aria-hidden /><AlertDescription>{t('notificationsSettings.test_ok')}</AlertDescription></Alert>
                ) : (
                    <Alert variant="destructive">
                        <AlertCircle aria-hidden />
                        <AlertTitle>{t('notificationsSettings.test_failed')}</AlertTitle>
                        <AlertDescription>
                            <ul className="space-y-1">{testResult.errors.map((e, i) => <li key={i} className="break-words">{e}</li>)}</ul>
                        </AlertDescription>
                    </Alert>
                ))}
            </SettingsCard>
        </div>
    );
};

/** In the texts it is <ext>: <link> is an empty element in HTML and would lose its words. */
function ExternalLink({ href, children }: { href: string; children?: ReactNode }) {
    return <a className="font-medium text-primary underline-offset-4 hover:underline" href={href} target="_blank" rel="noreferrer">{children}</a>;
}

/** One channel: its switch on the line, what to do and its fields only when it is on. */
function Channel({ icon, title, enabled, onToggle, setup, children }: {
    icon: ReactNode; title: string; enabled: boolean; onToggle: (v: boolean) => void; setup?: ReactNode; children: ReactNode;
}) {
    return (
        <section aria-label={title} className="py-3 first:pt-0 last:pb-0">
            <div className="flex min-h-9 items-center gap-3">
                <span className="flex w-5 shrink-0 justify-center [&_svg]:size-5" aria-hidden>{icon}</span>
                <h3 className="flex-1 text-sm font-medium">{title}</h3>
                <Switch checked={enabled} onCheckedChange={onToggle} aria-label={title} />
            </div>
            {enabled && (
                <div className="space-y-4 pb-2 pt-3 sm:pl-8">
                    {setup && <p className="max-w-[72ch] text-sm text-muted-foreground">{setup}</p>}
                    {children}
                </div>
            )}
        </section>
    );
}

// design-ok: the brands' own colours
const BRAND = { telegram: '#26A5E4', slack: ['#E01E5A', '#36C5F0', '#2EB67D', '#ECB22E'], teams: ['#5059C9', '#7B83EB', '#4B53BC'] };

function TelegramLogo() {
    return (
        <svg viewBox="0 0 24 24" aria-hidden>
            <circle cx="12" cy="12" r="12" fill={BRAND.telegram}/>
            <path className="fill-white" d="M5.4 11.9c3.5-1.5 5.8-2.5 7-3 3.3-1.4 4-1.6 4.5-1.6.1 0 .3 0 .4.1.1.1.2.2.2.3v.5c-.2 1.9-1 6.5-1.4 8.6-.2.9-.5 1.2-.8 1.200-.7.1-1.2-.5-1.900-.9l-2.6-1.8c-1.2-.8-.4-1.2.3-1.900.2-.2 3.2-2.9 3.2-3.1 0 0 0-.2-.1-.2s-.2 0-.3 0c-.1 0-1.7 1.1-4.8 3.2-.5.3-.9.5-1.2.5-.4 0-1.2-.2-1.7-.4-.7-.2-1.2-.3-1.2-.7 0-.2.3-.4.4-.8Z"/>
        </svg>
    );
}

function SlackLogo() {
    return (
        <svg viewBox="0 0 122.8 122.8" fill="none" aria-hidden>
            <path d="M25.8 77.6c0 7.1-5.8 12.9-12.9 12.9S0 84.7 0 77.6s5.8-12.9 12.9-12.9h12.9v12.9z" fill={BRAND.slack[0]}/>
            <path d="M32.3 77.6c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9v32.3c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V77.6z" fill={BRAND.slack[0]}/>
            <path d="M45.2 25.8c-7.1 0-12.9-5.8-12.9-12.9S38.1 0 45.2 0s12.9 5.8 12.9 12.9v12.9H45.2z" fill={BRAND.slack[1]}/>
            <path d="M45.2 32.3c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H12.9C5.8 58.1 0 52.3 0 45.2s5.8-12.9 12.9-12.9H45.2z" fill={BRAND.slack[1]}/>
            <path d="M97 45.2c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9-5.8 12.9-12.9 12.9H97V45.2z" fill={BRAND.slack[2]}/>
            <path d="M90.5 45.2c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V12.9C64.7 5.8 70.5 0 77.6 0s12.9 5.8 12.9 12.9v32.3z" fill={BRAND.slack[2]}/>
            <path d="M77.6 97c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9-12.9-5.8-12.9-12.9V97h12.9z" fill={BRAND.slack[3]}/>
            <path d="M77.6 90.5c-7.1 0-12.9-5.8-12.9-12.9s5.8-12.9 12.9-12.9h32.3c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H77.6z" fill={BRAND.slack[3]}/>
        </svg>
    );
}

function TeamsLogo() {
    return (
        <svg viewBox="0 0 23 23" aria-hidden>
            <path fill={BRAND.teams[0]} d="M13 7.5h5v5.5a4 4 0 0 1-4 4h-1v-9.5z"/>
            <path fill={BRAND.teams[1]} d="M15 7.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z"/>
            <path fill={BRAND.teams[2]} d="M15.5 7.5h-5v5.57A4.5 4.5 0 0 0 15 17.5h.5V7.5z"/>
            <path fill={BRAND.teams[1]} d="M11 12.5V8a.5.5 0 0 1 .5-.5h4.5v6a4.5 4.5 0 0 1-4.5 4.5 4.5 4.5 0 0 1-4.5-4.5V8a.5.5 0 0 1 .5-.5h3.5z"/>
            <rect fill={BRAND.teams[0]} x="3" y="7.5" width="9" height="9" rx="4.5"/>
        </svg>
    );
}

export default NotificationsSettings;
