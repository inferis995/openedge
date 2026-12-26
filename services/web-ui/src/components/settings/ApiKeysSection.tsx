import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { API_KEY_SCOPES, apiKeysApi, type ApiKey, type ApiKeyScope } from '@/api/apiKeys';
import { Key, Plus } from '@/components/icons';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { timeAgo } from '@/lib/relativeTime';

const DAY = 24 * 60 * 60 * 1000;

/** How long a new key lasts, in days; 0: it does not end. */
const LIFETIMES = [365, 90, 30, 0];

/** The keys the organization's machines call OpenEdge with: what each opens and until when. */
export function ApiKeysSection({ orgId }: { orgId: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const key = ['api-keys', orgId];
    const list = useQuery({ queryKey: key, queryFn: () => apiKeysApi.list(orgId) });
    const keys = list.data ?? [];
    const [creating, setCreating] = useState(false);

    const revoke = useMutation({
        mutationFn: (id: number) => apiKeysApi.revoke(orgId, id),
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

    const date = (iso: string) => new Date(iso).toLocaleDateString(i18n.language);
    const expiry = (k: ApiKey) => {
        if (!k.expires_at) return <span className="text-muted-foreground">{t('settingsUx.api_keys.no_end')}</span>;
        if (k.expired) return <StatusBadge tone="critical">{t('settingsUx.api_keys.expired_on', { date: date(k.expires_at) })}</StatusBadge>;
        if (k.expires_soon) return <StatusBadge tone="warning">{date(k.expires_at)}</StatusBadge>;
        return date(k.expires_at);
    };
    const create = <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden /> {t('orgInfra.key_create_title')}</Button>;

    return (
        <>
            <SettingsPageHeader actions={keys.length > 0 ? create : undefined} />
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <div className="rounded-lg border bg-card">
                    {keys.length === 0 ? (
                        <EmptyState icon={Key} title={t('settingsUx.empty.keys_title')} description={t('settingsUx.empty.keys_desc')} action={create} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('common.name')}</TableHead>
                                    <TableHead>{t('settingsUx.api_keys.opens')}</TableHead>
                                    <TableHead>{t('orgInfra.col_prefix')}</TableHead>
                                    <TableHead>{t('organizationsPage.col_created')}</TableHead>
                                    <TableHead>{t('settingsUx.api_keys.expires')}</TableHead>
                                    <TableHead className="whitespace-nowrap">{t('orgInfra.col_last_used')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {keys.map((k) => (
                                    <TableRow key={k.id}>
                                        <TableCell className="font-medium">
                                            {k.name}
                                            {k.edge_agent_name && <span className="block text-xs font-normal text-muted-foreground">{k.edge_agent_name}</span>}
                                        </TableCell>
                                        <TableCell>{k.scopes.map((s) => t(`settingsUx.api_keys.scope.${s}`)).join(', ')}</TableCell>
                                        <TableCell><code className="font-mono text-xs">{k.key_prefix}…</code></TableCell>
                                        <TableCell>
                                            {date(k.created_at)}
                                            {k.created_by && <span className="block text-xs text-muted-foreground">{k.created_by}</span>}
                                        </TableCell>
                                        <TableCell>{expiry(k)}</TableCell>
                                        <TableCell className={k.last_used_at ? undefined : 'text-muted-foreground'}>
                                            {k.last_used_at ? timeAgo(Date.parse(k.last_used_at), i18n.language) : t('orgInfra.never')}
                                        </TableCell>
                                        <TableCell>
                                            <RowActions label={k.name} actions={[{ id: 'revoke', label: t('ask.revoke'), destructive: true, onSelect: () => void askRevoke(k) }]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            {creating && <NewKeyDialog orgId={orgId} onClose={() => setCreating(false)} />}
        </>
    );
}

/**
 * Asks what the key is for and how long it lasts, then shows it once: only its
 * buttons close it, a click outside or Escape would lose it.
 */
function NewKeyDialog({ orgId, onClose }: { orgId: number; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState('');
    const [scopes, setScopes] = useState<ApiKeyScope[]>([]);
    const [days, setDays] = useState(LIFETIMES[0]);
    const create = useMutation({
        mutationFn: () => apiKeysApi.create(orgId, {
            name: name.trim(),
            scopes,
            expires_at: days ? new Date(Date.now() + days * DAY).toISOString() : null,
        }),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['api-keys', orgId] }); },
        onError: (e) => showApiError(e, t('orgInfra.key_create_failed')),
    });
    const made = create.data?.key;
    const submit = (e: FormEvent) => { e.preventDefault(); create.mutate(); };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent onInteractOutside={(e) => { if (made) e.preventDefault(); }} onEscapeKeyDown={(e) => { if (made) e.preventDefault(); }}>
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
                    <form className="space-y-6" onSubmit={submit}>
                        <Field label={t('common.name')} htmlFor="api-key-name">
                            <Input id="api-key-name" maxLength={100} placeholder={t('settingsUx.api_keys.name_placeholder')}
                                value={name} onChange={(e) => setName(e.target.value)} autoFocus />
                        </Field>
                        <fieldset>
                            <legend className="pb-1.5 text-sm font-medium">{t('settingsUx.api_keys.opens')}</legend>
                            {API_KEY_SCOPES.map((s) => (
                                <label key={s} className="flex cursor-pointer items-start gap-2 py-1.5 text-sm">
                                    <Checkbox className="mt-0.5" checked={scopes.includes(s)}
                                        onCheckedChange={(on) => setScopes((prev) => (on ? [...prev, s] : prev.filter((p) => p !== s)))} />
                                    <span>
                                        {t(`settingsUx.api_keys.scope.${s}`)}
                                        <span className="block text-xs text-muted-foreground">{t(`settingsUx.api_keys.scope_help.${s}`)}</span>
                                    </span>
                                </label>
                            ))}
                        </fieldset>
                        <Field label={t('settingsUx.api_keys.lifetime')} htmlFor="api-key-lifetime">
                            <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
                                <SelectTrigger id="api-key-lifetime"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    {LIFETIMES.map((d) => <SelectItem key={d} value={String(d)}>{t(`settingsUx.api_keys.days_${d}`)}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        </Field>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={create.isPending || !name.trim() || scopes.length === 0}>
                                {create.isPending ? t('orgInfra.creating') : t('orgInfra.key_create')}
                            </Button>
                        </DialogFooter>
                    </form>
                )}
            </DialogContent>
        </Dialog>
    );
}
