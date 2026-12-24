import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Bell, BellOff, Loader2, Send, Smartphone, Trash2 } from '@/components/icons';
import { pushApi, type PushPreferences } from '@/api/push';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { showApiError } from '@/lib/api-error-handler';
import { timeAgo } from '@/lib/relativeTime';
import {
    currentSubscription, defaultDeviceName, disablePush, enablePush, pushSupport, PushError,
    setUnsubscribeOnLogout, unsubscribeOnLogout,
} from '@/pwa/push';
import { useAuthStore } from '@/stores/useAuthStore';
import { NativeSelect } from '@/components/ui/native-select';

const SEVERITIES = ['info', 'warning', 'critical'] as const;

function browserZone(): string {
    try {
        return Intl.DateTimeFormat().resolvedOptions().timeZone || '';
    } catch {
        return '';
    }
}

/** A switch with its label as one touch target of at least 44px. */
function SwitchRow({ id, label, hint, checked, onChange, disabled }: {
    id: string; label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean;
}) {
    return (
        <div className="flex min-h-11 items-center justify-between gap-3">
            <Label htmlFor={id} className="flex-1 cursor-pointer py-2">
                <span className="block text-sm font-medium">{label}</span>
                {hint && <span className="block text-xs font-normal text-muted-foreground">{hint}</span>}
            </Label>
            <Switch id={id} checked={checked} onCheckedChange={onChange} disabled={disabled} />
        </div>
    );
}

/**
 * Push notifications: on this device, the user's other devices, and which
 * alarms reach them (lowest severity, quiet hours). On the profile page.
 */
export default function PushSettings() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const userId = useAuthStore((s) => s.user?.id);
    const support = pushSupport();
    const config = useQuery({ queryKey: ['push-config'], queryFn: pushApi.config });
    const devices = useQuery({ queryKey: ['push-devices'], queryFn: pushApi.devices });
    const prefsQuery = useQuery({ queryKey: ['push-prefs'], queryFn: pushApi.preferences });
    // The form: the saved preferences until the user changes one.
    const [draft, setDraft] = useState<PushPreferences | null>(null);
    const prefs = draft ?? prefsQuery.data ?? null;
    const [endpoint, setEndpoint] = useState<string | null>(null);
    const [deviceName, setDeviceName] = useState(defaultDeviceName());
    const [busy, setBusy] = useState(false);
    const [logoutOff, setLogoutOff] = useState(unsubscribeOnLogout());

    useEffect(() => {
        void currentSubscription().then((s) => setEndpoint(s?.endpoint ?? null)).catch(() => setEndpoint(null));
    }, []);
    const here = devices.data?.find((d) => d.endpoint === endpoint);

    const refresh = () => qc.invalidateQueries({ queryKey: ['push-devices'] });
    const turnOn = async () => {
        setBusy(true);
        try {
            await enablePush(deviceName.trim(), userId);
            setEndpoint((await currentSubscription())?.endpoint ?? null);
            toast.success(t('mobile.push.enabled_ok'));
            await refresh();
        } catch (e) {
            if (e instanceof PushError) {
                toast.error(e.code === 'denied' ? t('mobile.push.denied') : e.code === 'disabled' ? t('mobile.push.server_off') : t('mobile.push.unsupported'));
            } else {
                showApiError(e);
            }
        } finally {
            setBusy(false);
        }
    };
    const turnOff = async () => {
        setBusy(true);
        try {
            await disablePush();
            setEndpoint(null);
            toast.success(t('mobile.push.disabled_ok'));
            await refresh();
        } catch (e) {
            showApiError(e);
        } finally {
            setBusy(false);
        }
    };
    const test = useMutation({
        mutationFn: (id?: number) => pushApi.test(id),
        onSuccess: (res) => {
            const ok = res.filter((r) => r.ok).length;
            if (ok > 0) toast.success(t('mobile.push.test_sent', { count: ok }));
            else toast.error(t('mobile.push.test_failed'));
            void refresh();
        },
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: pushApi.remove,
        onSuccess: () => void refresh(),
        onError: (e) => showApiError(e),
    });
    const save = useMutation({
        mutationFn: (p: PushPreferences) => pushApi.savePreferences({ ...p, timezone: p.timezone || browserZone() }),
        onSuccess: (p) => {
            setDraft(null);
            qc.setQueryData(['push-prefs'], p);
            toast.success(t('common.saved'));
        },
        onError: (e) => showApiError(e),
    });
    const set = <K extends keyof PushPreferences>(k: K, v: PushPreferences[K]) => {
        if (prefs) setDraft({ ...prefs, [k]: v });
    };

    const blocked = support !== 'supported' ? t(`mobile.push.support_${support.replace(/-/g, '_')}`)
        : config.data && !config.data.enabled ? t('mobile.push.server_off_reason', { reason: config.data.reason }) : '';

    return (
        <section className="rounded-lg border bg-card p-4 sm:p-6 space-y-5" aria-labelledby="push-title">
            <div className="flex items-center gap-2">
                <Bell className="size-5" aria-hidden />
                <h2 id="push-title" className="font-semibold">{t('mobile.push.title')}</h2>
            </div>
            <p className="text-sm text-muted-foreground">{t('mobile.push.intro')}</p>

            {/* This device */}
            <div className="space-y-3 rounded-lg border p-3">
                <h3 className="flex items-center gap-2 text-sm font-semibold"><Smartphone className="size-4" aria-hidden /> {t('mobile.push.this_device')}</h3>
                {blocked ? (
                    <p className="text-sm text-amber-800 dark:text-amber-300" role="note">{blocked}</p>
                ) : here ? (
                    <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
                        <p className="flex-1 text-sm">{t('mobile.push.on_here', { name: here.device_name || defaultDeviceName() })}</p>
                        <Button variant="outline" className="min-h-11" onClick={() => test.mutate(here.id)} disabled={test.isPending}>
                            <Send className="size-4" aria-hidden /> {t('mobile.push.test')}
                        </Button>
                        <Button variant="outline" className="min-h-11" onClick={turnOff} disabled={busy}>
                            <BellOff className="size-4" aria-hidden /> {t('mobile.push.disable')}
                        </Button>
                    </div>
                ) : (
                    <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                        <div className="grid flex-1 gap-1">
                            <Label htmlFor="push-device-name">{t('mobile.push.device_name')}</Label>
                            <Input id="push-device-name" value={deviceName} maxLength={80} onChange={(e) => setDeviceName(e.target.value)} className="h-11 text-base md:text-sm" />
                        </div>
                        <Button className="min-h-11" onClick={turnOn} disabled={busy}>
                            {busy ? <Loader2 className="size-4 animate-spin" /> : <Bell className="size-4" aria-hidden />} {t('mobile.push.enable')}
                        </Button>
                    </div>
                )}
                <SwitchRow id="push-logout" label={t('mobile.push.logout_off')} hint={t('mobile.push.logout_off_hint')}
                    checked={logoutOff} onChange={(v) => { setLogoutOff(v); setUnsubscribeOnLogout(v); }} />
            </div>

            {/* Preferences */}
            {prefs && (
                <form className="space-y-2" onSubmit={(e) => { e.preventDefault(); save.mutate(prefs); }}>
                    <h3 className="text-sm font-semibold">{t('mobile.push.preferences')}</h3>
                    <SwitchRow id="push-enabled" label={t('mobile.push.pref_enabled')} checked={prefs.enabled} onChange={(v) => set('enabled', v)} />
                    <div className="grid gap-1 py-1">
                        <Label htmlFor="push-min-sev">{t('mobile.push.pref_min_severity')}</Label>
                        <NativeSelect id="push-min-sev" value={prefs.min_severity}
                            onChange={(e) => set('min_severity', e.target.value as PushPreferences['min_severity'])}
                            className="md:text-sm">
                            {SEVERITIES.map((s) => <option key={s} value={s}>{t(`mobile.push.severity_${s}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <SwitchRow id="push-cleared" label={t('mobile.push.pref_cleared')} checked={prefs.include_cleared} onChange={(v) => set('include_cleared', v)} />
                    <SwitchRow id="push-quiet" label={t('mobile.push.pref_quiet')} hint={t('mobile.push.pref_quiet_hint')}
                        checked={prefs.quiet_enabled} onChange={(v) => set('quiet_enabled', v)} />
                    {prefs.quiet_enabled && (
                        <div className="space-y-2 pl-1">
                            <div className="grid grid-cols-2 gap-3">
                                <div className="grid gap-1">
                                    <Label htmlFor="push-quiet-start">{t('mobile.push.quiet_from')}</Label>
                                    <Input id="push-quiet-start" type="time" value={prefs.quiet_start} onChange={(e) => set('quiet_start', e.target.value)} className="h-11 text-base md:text-sm" />
                                </div>
                                <div className="grid gap-1">
                                    <Label htmlFor="push-quiet-end">{t('mobile.push.quiet_to')}</Label>
                                    <Input id="push-quiet-end" type="time" value={prefs.quiet_end} onChange={(e) => set('quiet_end', e.target.value)} className="h-11 text-base md:text-sm" />
                                </div>
                            </div>
                            <SwitchRow id="push-quiet-crit" label={t('mobile.push.quiet_critical')} checked={prefs.quiet_allow_critical}
                                onChange={(v) => set('quiet_allow_critical', v)} />
                            <p className="text-xs text-muted-foreground">{t('mobile.push.timezone', { zone: prefs.timezone || browserZone() || '—' })}</p>
                        </div>
                    )}
                    <Button type="submit" className="min-h-11" disabled={save.isPending}>{t('common.save')}</Button>
                </form>
            )}

            {/* Devices */}
            <div className="space-y-2">
                <h3 className="text-sm font-semibold">{t('mobile.push.devices')}</h3>
                {!devices.data || devices.data.length === 0 ? (
                    <p className="text-sm text-muted-foreground">{t('mobile.push.no_devices')}</p>
                ) : (
                    <ul className="divide-y rounded-lg border">
                        {devices.data.map((d) => (
                            <li key={d.id} className="flex min-h-14 items-center gap-2 px-3 py-2">
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate text-sm font-medium">
                                        {d.device_name || t('mobile.push.unnamed')}{d.endpoint === endpoint && ` · ${t('mobile.push.this_one')}`}
                                    </span>
                                    <span className="block truncate text-xs text-muted-foreground">
                                        {d.last_error ? t('mobile.push.last_error', { error: d.last_error })
                                            : d.last_success_at ? t('mobile.push.last_ok', { ago: timeAgo(Date.parse(d.last_success_at), i18n.language) })
                                                : t('mobile.push.never')}
                                    </span>
                                </span>
                                <Button variant="ghost" size="icon" className="size-11" onClick={() => test.mutate(d.id)} disabled={test.isPending}
                                    aria-label={t('mobile.push.test_named', { name: d.device_name || t('mobile.push.unnamed') })}>
                                    <Send className="size-4" aria-hidden />
                                </Button>
                                <Button variant="ghost" size="icon" className="size-11 text-red-700 dark:text-red-400" onClick={() => remove.mutate(d.id)}
                                    aria-label={t('mobile.push.remove_named', { name: d.device_name || t('mobile.push.unnamed') })}>
                                    <Trash2 className="size-4" aria-hidden />
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}
            </div>
        </section>
    );
}
