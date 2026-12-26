import { useState, type FormEvent, type ReactNode } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Download, Key, Plus, RefreshCw, Webhook as WebhookIcon } from '@/components/icons';
import { apiKeysApi, type ApiKey } from '@/api/apiKeys';
import { invitesApi } from '@/api/invites';
import { organizationsApi } from '@/api/organizations';
import { webhooksApi, WEBHOOK_EVENTS, type Webhook, type WebhookEvent } from '@/api/webhooks';
import EdgeBoxesPanel from '@/components/EdgeBoxesPanel';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { timeAgo } from '@/lib/relativeTime';

/** The settings entries of an organization drawn here, each with its own header and actions. */
export type OrgIntegrationSection = 'edge' | 'apikeys' | 'invites' | 'webhooks';

type Org = { id: number; name: string };

/** Mounted per section (keyed by it), so a key or secret shown once is gone when the user moves on. */
export default function OrgSettingsSections({ org, section }: { org: Org; section: OrgIntegrationSection }) {
    switch (section) {
        case 'edge': return <EdgeSection org={org} />;
        case 'apikeys': return <ApiKeysSection org={org} />;
        case 'invites': return <InvitesSection org={org} />;
        case 'webhooks': return <WebhooksSection org={org} />;
    }
}

const Panel = ({ children }: { children: ReactNode }) => <div className="rounded-lg border bg-card">{children}</div>;

const ago = (iso: string, lang: string) => timeAgo(new Date(iso).getTime(), lang);

// ── Edge boxes ──────────────────────────────────────────────────────────────

function EdgeSection({ org }: { org: Org }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [downloading, setDownloading] = useState(false);
    const [newBoxName, setNewBoxName] = useState('');
    const { data: status, refetch, isFetching } = useQuery({
        queryKey: ['edge-status', org.id],
        queryFn: () => organizationsApi.getEdgeStatus(org.id),
        refetchInterval: 30_000,
    });

    const download = async (e: FormEvent) => {
        e.preventDefault();
        setDownloading(true);
        try {
            await organizationsApi.downloadEdgeInstaller(org.id, org.name, newBoxName.trim() || undefined);
            setNewBoxName('');
            void qc.invalidateQueries({ queryKey: ['edge-agents', org.id] });
            showApiSuccess(t('orgInfra.download_started'), t('orgInfra.download_started_desc'));
        } catch (err) {
            showApiError(err, t('orgInfra.download_failed'));
        } finally {
            setDownloading(false);
        }
    };

    return (
        <>
            <SettingsPageHeader />
            <SettingsCard title={t('orgInfra.who_polls')} description={t('orgInfra.who_polls_desc')}
                footer={(
                    <div className="flex w-full items-center gap-3 text-sm">
                        <span className="text-muted-foreground">{t('orgInfra.edge_status')}</span>
                        <StatusBadge tone={status?.online ? 'good' : 'neutral'}>{status?.online ? t('orgInfra.online') : t('orgInfra.offline')}</StatusBadge>
                        <span className="min-w-0 text-muted-foreground max-sm:hidden">
                            {status?.last_ping ? t('orgInfra.last_ping', { when: ago(status.last_ping, i18n.language) }) : t('orgInfra.no_heartbeat')}
                        </span>
                        <IconButton icon={RefreshCw} size="sm" label={t('common.refresh')} spin={isFetching} disabled={isFetching} className="-my-1 ml-auto"
                            onClick={() => void refetch()} />
                    </div>
                )}>
                <EdgeBoxesPanel orgId={org.id} />
            </SettingsCard>

            <SettingsCard title={t('orgInfra.install_box')} description={t('orgInfra.install_box_desc')}>
                <form className="flex flex-col gap-3 sm:flex-row sm:items-end" onSubmit={(e) => void download(e)}>
                    <Field label={t('orgInfra.box_name_aria')} htmlFor="edge-box-name" optional className="w-full sm:w-80">
                        <Input id="edge-box-name" value={newBoxName} onChange={(e) => setNewBoxName(e.target.value)} placeholder={t('orgInfra.box_name_placeholder')} />
                    </Field>
                    <Button type="submit" disabled={downloading}>
                        <Download size={16} aria-hidden /> {downloading ? t('orgInfra.generating') : t('orgInfra.download')}
                    </Button>
                </form>
            </SettingsCard>
        </>
    );
}

// ── API keys ────────────────────────────────────────────────────────────────

function ApiKeysSection({ org }: { org: Org }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const key = ['api-keys', org.id];
    const list = useQuery({ queryKey: key, queryFn: () => apiKeysApi.list(org.id) });
    const active = (list.data ?? []).filter((k: ApiKey) => !k.revoked_at);
    const [creating, setCreating] = useState(false);

    const revoke = useMutation({
        mutationFn: (keyId: number) => apiKeysApi.revoke(org.id, keyId),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: key });
            showApiSuccess(t('orgInfra.key_revoked'));
        },
        onError: (e) => showApiError(e, t('orgInfra.key_revoke_failed')),
    });
    const askRevoke = async (k: ApiKey) => {
        if (await confirmAction({ title: t('ask.revoke_key'), description: `${k.name}. ${t('ask.revoke_key_desc')}`, confirmLabel: t('ask.revoke'), destructive: true })) {
            revoke.mutate(k.id);
        }
    };
    const create = <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden /> {t('orgInfra.key_create_title')}</Button>;

    return (
        <>
            <SettingsPageHeader actions={active.length > 0 ? create : undefined} />
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Panel>
                    {active.length === 0 ? (
                        <EmptyState icon={Key} title={t('settingsUx.empty.keys_title')} description={t('settingsUx.empty.keys_desc')} action={create} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('common.name')}</TableHead>
                                    <TableHead>{t('orgInfra.col_prefix')}</TableHead>
                                    <TableHead>{t('organizationsPage.col_created')}</TableHead>
                                    <TableHead className="whitespace-nowrap">{t('orgInfra.col_last_used')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {active.map((k) => (
                                    <TableRow key={k.id}>
                                        <TableCell className="font-medium">{k.name}</TableCell>
                                        <TableCell><code className="font-mono text-xs">{k.key_prefix}…</code></TableCell>
                                        <TableCell>{new Date(k.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                        <TableCell className={k.last_used_at ? undefined : 'text-muted-foreground'}>
                                            {k.last_used_at ? ago(k.last_used_at, i18n.language) : t('orgInfra.never')}
                                        </TableCell>
                                        <TableCell>
                                            <RowActions label={k.name} actions={[{ id: 'revoke', label: t('ask.revoke'), destructive: true, onSelect: () => void askRevoke(k) }]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </Panel>
            </QueryState>
            {creating && <NewKeyDialog org={org} onClose={() => setCreating(false)} />}
        </>
    );
}

/** Asks the name, then shows the key once: only its button closes it, a click outside would lose it. */
function NewKeyDialog({ org, onClose }: { org: Org; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState('');
    const create = useMutation({
        mutationFn: () => apiKeysApi.create(org.id, name || 'default'),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['api-keys', org.id] }); },
        onError: (e) => showApiError(e, t('orgInfra.key_create_failed')),
    });
    // The server answers with `key`; the client's type still says `full_key`.
    const made = (create.data as { key?: string } | undefined)?.key ?? create.data?.full_key;
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent onInteractOutside={(e) => { if (made) e.preventDefault(); }}>
                <DialogHeader>
                    <DialogTitle>{made ? t('orgInfra.key_ready') : t('orgInfra.key_create_title')}</DialogTitle>
                    <DialogDescription>{made ? t('orgInfra.key_save_now') : t('orgInfra.key_create_desc')}</DialogDescription>
                </DialogHeader>
                {made ? (
                    <>
                        <CopyField value={made} label={t('orgInfra.key_create_title')} secret />
                        <DialogFooter><Button onClick={onClose}>{t('orgInfra.saved_it')}</Button></DialogFooter>
                    </>
                ) : (
                    <form className="space-y-6" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
                        <Field label={t('common.name')} htmlFor="api-key-name" hint={t('orgInfra.key_name_hint')}>
                            <Input id="api-key-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('orgInfra.key_name_placeholder')} autoFocus />
                        </Field>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={create.isPending}>{create.isPending ? t('orgInfra.creating') : t('orgInfra.key_create')}</Button>
                        </DialogFooter>
                    </form>
                )}
            </DialogContent>
        </Dialog>
    );
}

// ── Invites ─────────────────────────────────────────────────────────────────

function InvitesSection({ org }: { org: Org }) {
    const { t } = useTranslation();
    const [email, setEmail] = useState('');
    const [role, setRole] = useState<'user' | 'admin'>('user');
    const [created, setCreated] = useState<{ token: string; email: string } | null>(null);
    const create = useMutation({
        mutationFn: () => invitesApi.create(org.id, { email, role }),
        onSuccess: (data) => {
            setCreated({ token: data.token, email: data.email });
            setEmail('');
            showApiSuccess(t('orgInfra.invite_created'), t('orgInfra.invite_created_desc', { email: data.email }));
        },
        onError: (e) => showApiError(e, t('orgInfra.invite_failed')),
    });
    return (
        <>
            <SettingsPageHeader />
            <form noValidate onSubmit={(e) => { e.preventDefault(); if (email) create.mutate(); }}>
                <SettingsCard title={t('orgInfra.invite_title')} description={t('orgInfra.invite_footer')}
                    footer={(
                        <Button type="submit" disabled={create.isPending || !email}>
                            {create.isPending ? t('orgInfra.creating') : t('orgInfra.invite_generate')}
                        </Button>
                    )}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('orgInfra.email')} htmlFor="invite-email">
                            <Input id="invite-email" type="email" placeholder={t('orgInfra.email_placeholder')} value={email} onChange={(e) => setEmail(e.target.value)} />
                        </Field>
                        <Field label={t('orgInfra.role')} htmlFor="invite-role">
                            <Select value={role} onValueChange={(v) => setRole(v as 'user' | 'admin')}>
                                <SelectTrigger id="invite-role"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="user">{t('orgInfra.role_user')}</SelectItem>
                                    <SelectItem value="admin">{t('orgInfra.role_admin')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </Field>
                    </div>
                </SettingsCard>
            </form>
            {created && (
                <SettingsCard title={t('orgInfra.invite_link_for', { email: created.email })} description={t('orgInfra.invite_link_hint')}>
                    <CopyField value={`${window.location.origin}/accept-invite?token=${created.token}`} label={t('orgInfra.invite_link')} />
                </SettingsCard>
            )}
        </>
    );
}

// ── Webhooks ────────────────────────────────────────────────────────────────

const EVENT_GROUPS = [
    { key: 'alarms', events: WEBHOOK_EVENTS.filter((e) => e.value.startsWith('alarm.')) },
    { key: 'rules', events: WEBHOOK_EVENTS.filter((e) => e.value.startsWith('rule.')) },
    { key: 'plant', events: WEBHOOK_EVENTS.filter((e) => !/^(alarm|rule)\./.test(e.value)) },
];

function useEventName() {
    const { t } = useTranslation();
    return (ev: string) => t(`orgInfra.wh_event.${ev.replace('.', '_')}`, { defaultValue: WEBHOOK_EVENTS.find((e) => e.value === ev)?.label ?? ev });
}

function WebhooksSection({ org }: { org: Org }) {
    const { t, i18n } = useTranslation();
    const eventName = useEventName();
    const [creating, setCreating] = useState(false);
    const list = useQuery<Webhook[]>({ queryKey: ['webhooks', org.id], queryFn: () => webhooksApi.list(org.id) });
    const webhooks = list.data ?? [];
    const remove = useMutation({
        mutationFn: (id: number) => webhooksApi.delete(org.id, id),
        onSuccess: () => { void list.refetch(); toast.success(t('orgInfra.wh_deleted')); },
        onError: (e) => showApiError(e, t('orgInfra.wh_delete_failed')),
    });
    const askRemove = async (wh: Webhook) => {
        if (await confirmAction({ title: t('ask.delete_webhook'), description: wh.url, destructive: true })) remove.mutate(wh.id);
    };
    const create = <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden /> {t('orgInfra.wh_new')}</Button>;

    return (
        <>
            <SettingsPageHeader actions={webhooks.length > 0 ? create : undefined} />
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Panel>
                    {webhooks.length === 0 ? (
                        <EmptyState icon={WebhookIcon} title={t('settingsUx.empty.webhooks_title')} description={t('settingsUx.empty.webhooks_desc')} action={create} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('orgInfra.wh_url')}</TableHead>
                                    <TableHead>{t('orgInfra.col_events')}</TableHead>
                                    <TableHead className="whitespace-nowrap">{t('orgInfra.col_last_call')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {webhooks.map((wh) => {
                                    const ok = !!wh.last_status_code && wh.last_status_code >= 200 && wh.last_status_code < 300;
                                    return (
                                        <TableRow key={wh.id}>
                                            <TableCell className="align-top sm:max-w-80 sm:truncate" title={wh.url}><code className="min-w-0 font-mono text-xs">{wh.url}</code></TableCell>
                                            <TableCell className="min-w-48 align-top">{wh.events.map(eventName).join(', ')}</TableCell>
                                            <TableCell className="align-top">
                                                {wh.last_triggered_at ? (
                                                    <div className="min-w-0 space-y-0.5">
                                                        <StatusBadge tone={ok ? 'good' : 'critical'}>
                                                            {ok ? t('orgInfra.wh_answered') : wh.last_status_code ? t('orgInfra.wh_refused', { code: wh.last_status_code }) : t('orgInfra.wh_no_answer')}
                                                        </StatusBadge>
                                                        <p className="text-xs text-muted-foreground">{ago(wh.last_triggered_at, i18n.language)}</p>
                                                        {!ok && wh.last_error && <p className="text-xs text-muted-foreground max-sm:[overflow-wrap:anywhere] sm:break-words">{wh.last_error}</p>}
                                                    </div>
                                                ) : <span className="text-muted-foreground">{t('orgInfra.never')}</span>}
                                            </TableCell>
                                            <TableCell className="align-top">
                                                <RowActions label={wh.url} className="-my-1"
                                                    actions={[{ id: 'delete', label: t('common.delete'), destructive: true, onSelect: () => void askRemove(wh) }]} />
                                            </TableCell>
                                        </TableRow>
                                    );
                                })}
                            </TableBody>
                        </Table>
                    )}
                </Panel>
            </QueryState>
            {creating && <NewWebhookDialog org={org} onClose={() => setCreating(false)} onCreated={() => void list.refetch()} />}
        </>
    );
}

/** Asks where and what, then shows the signing secret once. */
function NewWebhookDialog({ org, onClose, onCreated }: { org: Org; onClose: () => void; onCreated: () => void }) {
    const { t } = useTranslation();
    const eventName = useEventName();
    const [url, setUrl] = useState('');
    const [events, setEvents] = useState<WebhookEvent[]>([]);
    const [secret, setSecret] = useState<string | null>(null);
    const create = useMutation({
        mutationFn: () => webhooksApi.create(org.id, { url, events }),
        onSuccess: (wh) => {
            onCreated();
            toast.success(t('orgInfra.wh_created'));
            if (wh.secret) setSecret(wh.secret); else onClose();
        },
        onError: (e) => showApiError(e, t('orgInfra.wh_create_failed')),
    });
    const toggle = (ev: WebhookEvent) => setEvents((prev) => (prev.includes(ev) ? prev.filter((e) => e !== ev) : [...prev, ev]));

    if (secret) {
        return (
            <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
                <DialogContent onInteractOutside={(e) => e.preventDefault()}>
                    <DialogHeader>
                        <DialogTitle>{t('orgInfra.wh_secret_title')}</DialogTitle>
                        <DialogDescription>
                            {t('orgInfra.wh_secret_hint_before')}<code className="font-mono">X-OpenEdge-Signature</code>{t('orgInfra.wh_secret_hint_after')}
                        </DialogDescription>
                    </DialogHeader>
                    <CopyField value={secret} label={t('orgInfra.wh_secret_title')} secret />
                    <DialogFooter><Button onClick={onClose}>{t('orgInfra.saved_it')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        );
    }
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('orgInfra.wh_new')}</DialogTitle>
                    <DialogDescription>{t('orgInfra.wh_new_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-6" noValidate onSubmit={(e) => { e.preventDefault(); if (url && events.length > 0) create.mutate(); }}>
                    <Field label={t('orgInfra.wh_url')} htmlFor="wh-url">
                        <Input id="wh-url" type="url" placeholder={t('orgInfra.wh_url_placeholder')} value={url} onChange={(e) => setUrl(e.target.value)} />
                    </Field>
                    <fieldset className="space-y-3">
                        <legend className="text-sm font-medium">{t('orgInfra.wh_events')}</legend>
                        <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
                            {EVENT_GROUPS.map((g) => (
                                <div key={g.key} className={g.key === 'alarms' ? 'sm:row-span-2' : undefined}>
                                    <p className="pb-1 text-sm text-muted-foreground">{t(`orgInfra.wh_group.${g.key}`)}</p>
                                    {g.events.map((ev) => (
                                        <label key={ev.value} className="flex cursor-pointer items-center gap-2 py-1 text-sm max-sm:py-2">
                                            <Checkbox checked={events.includes(ev.value)} onCheckedChange={() => toggle(ev.value)} />{eventName(ev.value)}
                                        </label>
                                    ))}
                                </div>
                            ))}
                        </div>
                    </fieldset>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={create.isPending || !url || events.length === 0}>
                            {create.isPending ? t('orgInfra.creating') : t('orgInfra.wh_add')}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
