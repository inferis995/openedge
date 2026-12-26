import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, Plus } from '@/components/icons';
import { mqttClientsApi, type MqttExternalClient } from '@/api/mqttClients';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

/** A login to carry to the other system: just made, with a new password, or shown again. */
interface Login { kind: 'created' | 'rotated' | 'shown'; username: string; password: string; broker?: string }

/**
 * MQTT logins for the organization's external systems: a SCADA, Node-RED, a
 * MES. Each reads this organization's data and nothing else, and can be
 * revoked on its own.
 */
export default function MqttClientsPanel({ orgId }: { orgId: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [creating, setCreating] = useState(false);
    const [login, setLogin] = useState<Login | null>(null);
    const [rotating, setRotating] = useState<MqttExternalClient | null>(null);

    const list = useQuery({ queryKey: ['mqtt-clients', orgId], queryFn: () => mqttClientsApi.list(orgId) });
    const clients = list.data ?? [];
    const refresh = () => void qc.invalidateQueries({ queryKey: ['mqtt-clients', orgId] });

    const create = useMutation({
        mutationFn: (v: { description: string; password: string }) => mqttClientsApi.create(orgId, v.description.trim(), v.password.trim() || undefined),
        onSuccess: (c) => {
            setLogin({
                kind: 'created', username: c.username, password: c.password,
                broker: `${c.broker_tls ? 'mqtts' : 'mqtt'}://${c.broker_host}:${c.broker_port}`,
            });
            setCreating(false);
            refresh();
        },
        onError: (e) => showApiError(e),
    });
    const rotate = useMutation({
        mutationFn: ({ id, password }: { id: number; password?: string }) => mqttClientsApi.rotate(orgId, id, password),
        onSuccess: (r) => {
            setLogin({ kind: 'rotated', username: r.username, password: r.password });
            setRotating(null);
            refresh();
        },
        onError: (e) => showApiError(e),
    });
    const reveal = useMutation({
        mutationFn: (id: number) => mqttClientsApi.reveal(orgId, id),
        onSuccess: (r) => setLogin({ kind: 'shown', username: r.username, password: r.password }),
        onError: (e) => showApiError(e),
    });
    const toggle = useMutation({
        mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) => mqttClientsApi.setEnabled(orgId, id, enabled),
        onSuccess: refresh,
        onError: (e) => showApiError(e),
    });
    const writeGrant = useMutation({
        mutationFn: ({ id, canWrite }: { id: number; canWrite: boolean }) => mqttClientsApi.setWrite(orgId, id, canWrite),
        onSuccess: refresh,
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: (id: number) => mqttClientsApi.remove(orgId, id),
        onSuccess: refresh,
        onError: (e) => showApiError(e),
    });

    const askReveal = async (c: MqttExternalClient) => {
        if (await confirmAction({ title: t('mqttClients.show_title'), description: t('mqttClients.show_desc'), confirmLabel: t('mqttClients.show') })) reveal.mutate(c.id);
    };
    const askWrite = async (c: MqttExternalClient) => {
        if (c.can_write || await confirmAction({
            title: t('mqttClients.grant_write_title', { name: c.description }),
            description: t('mqttClients.grant_write_desc'),
            confirmLabel: t('mqttClients.grant_write'),
        })) writeGrant.mutate({ id: c.id, canWrite: !c.can_write });
    };
    const askRemove = async (c: MqttExternalClient) => {
        if (await confirmAction({
            title: t('mqttClients.revoke_title', { name: c.description }),
            description: t('mqttClients.revoke_desc'),
            confirmLabel: t('mqttClients.revoke'),
            destructive: true,
        })) remove.mutate(c.id);
    };
    const newButton = <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden /> {t('mqttClients.new')}</Button>;

    return (
        <>
            <SettingsPageHeader actions={clients.length > 0 ? newButton : undefined} />
            <Section title={t('mqttClients.list_title')} description={t('mqttClients.intro')}>
                <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {clients.length === 0 ? (
                            <EmptyState icon={KeyRound} title={t('mqttClients.empty_title')} description={t('mqttClients.empty_desc')} action={newButton} />
                        ) : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('mqttClients.what_for')}</TableHead>
                                        <TableHead>{t('mqttClients.status')}</TableHead>
                                        <TableHead>{t('mqttClients.rights')}</TableHead>
                                        <TableHead>{t('common.created_at')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {clients.map((c) => (
                                        <TableRow key={c.id}>
                                            <TableCell>
                                                <div className="min-w-0">
                                                    <p className="font-medium">{c.description}</p>
                                                    <p className="break-all font-mono text-xs text-muted-foreground">{c.username}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell>
                                                <StatusBadge tone={!c.on_broker ? 'critical' : c.enabled ? 'good' : 'neutral'}>
                                                    {!c.on_broker ? t('mqttClients.stale') : c.enabled ? t('mqttClients.active') : t('mqttClients.disabled')}
                                                </StatusBadge>
                                            </TableCell>
                                            <TableCell>{c.can_write ? t('mqttClients.can_write') : t('mqttClients.read_only')}</TableCell>
                                            <TableCell className="whitespace-nowrap">{new Date(c.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                            <TableCell>
                                                <RowActions label={c.description} actions={[
                                                    { id: 'show', label: t('mqttClients.show'), onSelect: () => void askReveal(c), disabled: reveal.isPending },
                                                    { id: 'rotate', label: t('mqttClients.rotate'), onSelect: () => setRotating(c) },
                                                    { id: 'write', label: c.can_write ? t('mqttClients.revoke_write') : t('mqttClients.grant_write'), onSelect: () => void askWrite(c), disabled: writeGrant.isPending },
                                                    { id: 'enabled', label: c.enabled ? t('mqttClients.disable') : t('mqttClients.enable'), onSelect: () => toggle.mutate({ id: c.id, enabled: !c.enabled }), disabled: toggle.isPending },
                                                    { id: 'revoke', label: t('mqttClients.revoke'), destructive: true, separatorBefore: true, onSelect: () => void askRemove(c) },
                                                ]} />
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                </QueryState>
                {creating && <NewLoginDialog busy={create.isPending} onClose={() => setCreating(false)} onCreate={(v) => create.mutate(v)} />}
                {rotating && (
                    <RotateDialog name={rotating.description} busy={rotate.isPending} onClose={() => setRotating(null)}
                        onRotate={(password) => rotate.mutate({ id: rotating.id, password })} />
                )}
                {login && <LoginDialog login={login} orgId={orgId} onClose={() => setLogin(null)} />}
            </Section>
        </>
    );
}

function NewLoginDialog({ busy, onClose, onCreate }: { busy: boolean; onClose: () => void; onCreate: (v: { description: string; password: string }) => void }) {
    const { t } = useTranslation();
    const [description, setDescription] = useState('');
    // Optional operator-chosen secret (12+ characters); empty: the server makes one.
    const [password, setPassword] = useState('');
    const tooShort = password !== '' && password.trim().length < 12;
    const submit = (e: FormEvent) => {
        e.preventDefault();
        if (description.trim() && !tooShort) onCreate({ description, password });
    };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('mqttClients.new')}</DialogTitle>
                    <DialogDescription>{t('mqttClients.new_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-4" onSubmit={submit}>
                    <Field label={t('mqttClients.what_for')} htmlFor="mqtt-client-desc" hint={t('mqttClients.what_for_ph')}>
                        <Input id="mqtt-client-desc" value={description} maxLength={100} autoFocus onChange={(e) => setDescription(e.target.value)} />
                    </Field>
                    <Field label={t('mqttClients.password')} htmlFor="mqtt-client-pw" optional hint={t('mqttClients.password_opt_ph')}>
                        <PasswordInput id="mqtt-client-pw" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!description.trim() || tooShort || busy}>{t('mqttClients.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

function RotateDialog({ name, busy, onClose, onRotate }: { name: string; busy: boolean; onClose: () => void; onRotate: (password?: string) => void }) {
    const { t } = useTranslation();
    const [mode, setMode] = useState<'generate' | 'custom'>('generate');
    const [password, setPassword] = useState('');
    const submit = (e: FormEvent) => {
        e.preventDefault();
        onRotate(mode === 'custom' ? password.trim() : undefined);
    };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{t('mqttClients.rotate_title', { name })}</DialogTitle>
                    <DialogDescription>{t('mqttClients.rotate_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-4" onSubmit={submit}>
                    <RadioGroup value={mode} onValueChange={(v) => setMode(v as 'generate' | 'custom')} aria-label={t('mqttClients.password')}>
                        {(['generate', 'custom'] as const).map((m) => (
                            <label key={m} className="flex items-center gap-2 py-1 text-sm">
                                <RadioGroupItem value={m} /> {t(`mqttClients.rotate_${m}`)}
                            </label>
                        ))}
                    </RadioGroup>
                    {mode === 'custom' && (
                        <Field label={t('mqttClients.new_password')} htmlFor="mqtt-rotate-pw" hint={t('mqttClients.password_custom_ph')}>
                            <PasswordInput id="mqtt-rotate-pw" autoComplete="new-password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
                        </Field>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={busy || (mode === 'custom' && password.trim().length < 12)}>{t('mqttClients.rotate')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

/** Closed only by its buttons: a click outside would lose what is being copied. */
function LoginDialog({ login, orgId, onClose }: { login: Login; orgId: number; onClose: () => void }) {
    const { t } = useTranslation();
    const rows = [
        ...(login.broker ? [{ id: 'broker', value: login.broker }] : []),
        { id: 'username', value: login.username },
        { id: 'password', value: login.password, secret: true },
        { id: 'topics', value: `uns/${orgId}/#` },
        { id: 'topics_sparkplug', value: 'spBv1.0/#' },
    ];
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent onInteractOutside={(e) => e.preventDefault()}>
                <DialogHeader>
                    <DialogTitle>{t(`mqttClients.login_${login.kind}`)}</DialogTitle>
                    <DialogDescription>{t('mqttClients.once')}</DialogDescription>
                </DialogHeader>
                <div className="space-y-4">
                    {rows.map((r) => (
                        <Field key={r.id} label={t(`mqttClients.${r.id}`)} htmlFor={`mqtt-login-${r.id}`}>
                            <CopyField id={`mqtt-login-${r.id}`} value={r.value} label={t(`mqttClients.${r.id}`)} secret={r.secret} />
                        </Field>
                    ))}
                </div>
                <DialogFooter><Button onClick={onClose}>{t('mqttClients.saved_it')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
