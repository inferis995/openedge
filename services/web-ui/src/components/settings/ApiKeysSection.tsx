import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, Eye, EyeOff, Key, Trash2 } from 'lucide-react';
import { toast } from 'sonner';

import { API_KEY_SCOPES, apiKeysApi, type ApiKey, type ApiKeyScope } from '@/api/apiKeys';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { timeAgo } from '@/lib/relativeTime';

const DAY = 24 * 60 * 60 * 1000;

/** How long a new key lasts, in days; 0: it does not end. */
const LIFETIMES = [365, 90, 30, 0];

/**
 * The keys the organization's machines call OpenEdge with. Mounted per
 * section, so a key shown once is gone when the user moves on.
 */
export function ApiKeysSection({ orgId }: { orgId: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState('');
    const [scopes, setScopes] = useState<ApiKeyScope[]>([]);
    const [days, setDays] = useState(LIFETIMES[0]);
    const [created, setCreated] = useState<string | null>(null);
    const [revealed, setRevealed] = useState(false);

    const { data: keys = [], isFetching } = useQuery({ queryKey: ['api-keys', orgId], queryFn: () => apiKeysApi.list(orgId) });
    const refresh = () => qc.invalidateQueries({ queryKey: ['api-keys', orgId] });

    const create = useMutation({
        mutationFn: () => apiKeysApi.create(orgId, {
            name: name.trim(),
            scopes,
            expires_at: days ? new Date(Date.now() + days * DAY).toISOString() : null,
        }),
        onSuccess: (made) => {
            refresh();
            setCreated(made.key);
            setRevealed(false);
            setName('');
            setScopes([]);
        },
        onError: (e) => showApiError(e, t('orgInfra.key_create_failed')),
    });

    const revoke = useMutation({
        mutationFn: (id: number) => apiKeysApi.revoke(orgId, id),
        onSuccess: () => { refresh(); showApiSuccess(t('orgInfra.key_revoked')); },
        onError: (e) => showApiError(e, t('orgInfra.key_revoke_failed')),
    });

    const date = (iso: string) => new Date(iso).toLocaleDateString(i18n.language);

    const expiry = (k: ApiKey) => {
        if (!k.expires_at) return t('settingsUx.api_keys.no_end');
        if (k.expired) return <StatusBadge tone="critical">{t('settingsUx.api_keys.expired_on', { date: date(k.expires_at) })}</StatusBadge>;
        if (k.expires_soon) return <StatusBadge tone="warning">{date(k.expires_at)}</StatusBadge>;
        return date(k.expires_at);
    };

    return (
        <div className="space-y-4">
            {created && (
                <div className="space-y-2 rounded-lg border border-status-warning/30 bg-status-warning/10 p-4">
                    <p className="text-sm font-semibold text-status-warning">{t('orgInfra.key_save_now')}</p>
                    <div className="flex items-center gap-2">
                        <code className="flex-1 break-all rounded border bg-background px-2 py-1 font-mono text-xs">
                            {revealed ? created : created.replace(/./g, '•')}
                        </code>
                        <Button variant="ghost" size="icon" aria-label={t(revealed ? 'settingsUx.api_keys.hide' : 'settingsUx.api_keys.show')} onClick={() => setRevealed(v => !v)}>
                            {revealed ? <EyeOff size={16} /> : <Eye size={16} />}
                        </Button>
                        <Button variant="ghost" size="icon" aria-label={t('settingsUx.copy')}
                            onClick={() => { navigator.clipboard.writeText(created); toast.success(t('settingsUx.api_keys.copied')); }}>
                            <Copy size={16} />
                        </Button>
                    </div>
                </div>
            )}

            <form className="space-y-4 rounded-lg border bg-card p-4" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
                <p className="text-sm font-medium">{t('orgInfra.key_create_title')}</p>
                <div className="grid max-w-xl gap-4 sm:grid-cols-[1fr_12rem]">
                    <div className="space-y-1.5">
                        <Label htmlFor="api-key-name">{t('common.name')}</Label>
                        <Input id="api-key-name" maxLength={100} placeholder={t('settingsUx.api_keys.name_placeholder')}
                            value={name} onChange={(e) => setName(e.target.value)} />
                    </div>
                    <div className="space-y-1.5">
                        <Label htmlFor="api-key-lifetime">{t('settingsUx.api_keys.lifetime')}</Label>
                        <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
                            <SelectTrigger id="api-key-lifetime"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                {LIFETIMES.map(d => <SelectItem key={d} value={String(d)}>{t(`settingsUx.api_keys.days_${d}`)}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </div>
                </div>
                <fieldset className="space-y-2">
                    <legend className="text-sm font-medium">{t('settingsUx.api_keys.opens')}</legend>
                    {API_KEY_SCOPES.map(s => (
                        <div key={s} className="flex items-start gap-2">
                            <Checkbox id={`api-key-${s}`} className="mt-0.5" checked={scopes.includes(s)}
                                onCheckedChange={(on) => setScopes(prev => on ? [...prev, s] : prev.filter(p => p !== s))} />
                            <Label htmlFor={`api-key-${s}`} className="font-normal leading-snug">
                                {t(`settingsUx.api_keys.scope.${s}`)}
                                <span className="block text-xs text-muted-foreground">{t(`settingsUx.api_keys.scope_help.${s}`)}</span>
                            </Label>
                        </div>
                    ))}
                </fieldset>
                <Button type="submit" className="gap-2" disabled={create.isPending || !name.trim() || scopes.length === 0}>
                    <Key size={16} />
                    {create.isPending ? t('orgInfra.creating') : t('common.create')}
                </Button>
            </form>

            {keys.length > 0 && (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.name')}</TableHead>
                                <TableHead>{t('settingsUx.api_keys.opens')}</TableHead>
                                <TableHead>{t('orgInfra.col_prefix')}</TableHead>
                                <TableHead>{t('common.created_at')}</TableHead>
                                <TableHead>{t('settingsUx.api_keys.expires')}</TableHead>
                                <TableHead>{t('orgInfra.col_last_used')}</TableHead>
                                <TableHead className="w-[60px]" />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {keys.map(k => (
                                <TableRow key={k.id}>
                                    <TableCell className="text-sm font-medium">
                                        {k.name}
                                        {k.edge_agent_name && <span className="block text-xs font-normal text-muted-foreground">{k.edge_agent_name}</span>}
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex flex-wrap gap-1">
                                            {k.scopes.map(s => <Badge key={s} variant="secondary">{t(`settingsUx.api_keys.scope.${s}`)}</Badge>)}
                                        </div>
                                    </TableCell>
                                    <TableCell><code className="rounded bg-muted px-1.5 py-0.5 text-xs">{k.key_prefix}…</code></TableCell>
                                    <TableCell className="text-xs text-muted-foreground">
                                        {date(k.created_at)}
                                        {k.created_by && <span className="block">{k.created_by}</span>}
                                    </TableCell>
                                    <TableCell className="text-xs text-muted-foreground">{expiry(k)}</TableCell>
                                    <TableCell className="text-xs text-muted-foreground">
                                        {k.last_used_at ? timeAgo(Date.parse(k.last_used_at), i18n.language) : t('orgInfra.never')}
                                    </TableCell>
                                    <TableCell>
                                        <Button variant="ghost" size="icon" aria-label={t('ask.revoke')}
                                            className="text-status-critical hover:bg-status-critical/10 hover:text-status-critical"
                                            onClick={async () => {
                                                if (await confirmAction({ title: t('ask.revoke_key'), description: t('ask.revoke_key_desc'), confirmLabel: t('ask.revoke'), destructive: true })) {
                                                    revoke.mutate(k.id);
                                                }
                                            }}>
                                            <Trash2 size={16} />
                                        </Button>
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}

            {!isFetching && keys.length === 0 && !created && (
                <EmptyState icon={Key} className="rounded-lg border border-dashed"
                    title={t('settingsUx.empty.keys_title')} description={t('settingsUx.empty.keys_desc')} />
            )}
        </div>
    );
}
