import { useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { AlertTriangle, Check, X } from '@/components/icons';
import { edgeAgentsApi, EdgeAgent, EdgeAgentScope } from '@/api/edgeAgents';
import { showApiSuccess, showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { useTranslation } from 'react-i18next';

// A box not heard from for this long is offline. Its heartbeat leaves every 30 seconds.
const OFFLINE_AFTER_MS = 2 * 60 * 1000;

interface Props {
    orgId: number;
}

// Who polls which PLC, and the boxes of this organization.
//
// One rule: a gateway is polled by the box it is assigned to, or by the
// server. One table shows it: how many are the server's, how many each box's,
// and above it, if any, the ones nobody polls.
export default function EdgeBoxesPanel({ orgId }: Props) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const key = ['edge-agents', orgId];

    const { data, isLoading, isError, error, refetch, dataUpdatedAt } = useQuery({
        queryKey: key,
        queryFn: () => edgeAgentsApi.list(orgId),
        refetchInterval: 30_000,
    });

    const [editing, setEditing] = useState<number | null>(null);
    const [draftName, setDraftName] = useState('');

    const update = useMutation({
        mutationFn: (v: { id: number; name?: string; scope?: EdgeAgentScope }) =>
            edgeAgentsApi.update(orgId, v.id, { name: v.name, scope: v.scope }),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: key });
            setEditing(null);
            showApiSuccess(t('edgeBoxes.updated'));
        },
        onError: (e) => showApiError(e, t('edgeBoxes.update_failed')),
    });

    const remove = useMutation({
        mutationFn: (id: number) => edgeAgentsApi.remove(orgId, id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: key });
            showApiSuccess(t('edgeBoxes.removed'), t('edgeBoxes.removed_desc'));
        },
        onError: (e) => showApiError(e, t('edgeBoxes.remove_failed')),
    });

    if (isError && !data) return <ErrorState error={error} onRetry={() => void refetch()} />;
    if (isLoading || !data) {
        return <div className="space-y-2" aria-busy="true"><Skeleton className="h-9" /><Skeleton className="h-9" /></div>;
    }

    // Measured against when the list was fetched (every 30s), so render stays pure.
    const online = (a: EdgeAgent) =>
        !!a.last_seen_at && dataUpdatedAt - new Date(a.last_seen_at).getTime() < OFFLINE_AFTER_MS;

    const askRemove = async (a: EdgeAgent) => {
        if (await confirmAction({ title: i18n.t('ask.remove_box', { name: a.name }), description: i18n.t('ask.remove_box_desc', { count: a.gateways }), confirmLabel: i18n.t('ask.remove'), destructive: true })) {
            remove.mutate(a.id);
        }
    };

    return (
        <div className="space-y-3">
            {data.unpolled_gateways > 0 && (
                <Alert variant="warning">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('edgeBoxes.unpolled', { count: data.unpolled_gateways })}</AlertTitle>
                    <AlertDescription>{t('edgeBoxes.unpolled_hint')}</AlertDescription>
                </Alert>
            )}

            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('edgeBoxes.col_box')}</TableHead>
                        <TableHead>{t('edgeBoxes.col_status')}</TableHead>
                        <TableHead>{t('edgeBoxes.col_polls')}</TableHead>
                        <TableHead className="text-right">{t('common.gateway')}</TableHead>
                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {/* The server first: it polls what no box has. */}
                    <TableRow>
                        <TableCell className="font-medium">{t('edgeBoxes.server')}</TableCell>
                        <TableCell className="text-muted-foreground">–</TableCell>
                        <TableCell className="text-muted-foreground">{t(data.server_polls ? 'edgeBoxes.server_polls' : 'edgeBoxes.server_no_poll')}</TableCell>
                        <TableCell className="text-right">{data.server_polls ? data.server_gateways : 0}</TableCell>
                        <TableCell className="max-sm:hidden!" />
                    </TableRow>
                    {data.agents.map((a) => (
                        <TableRow key={a.id}>
                            <TableCell className="min-w-40">
                                {editing === a.id ? (
                                    <form className="flex items-center gap-1" onSubmit={(e) => { e.preventDefault(); update.mutate({ id: a.id, name: draftName }); }}>
                                        <Input autoFocus value={draftName} onChange={(e) => setDraftName(e.target.value)}
                                            onKeyDown={(e) => { if (e.key === 'Escape') setEditing(null); }} aria-label={t('edgeBoxes.name_aria')} />
                                        <IconButton icon={Check} size="sm" label={t('edgeBoxes.save_name')} type="submit" />
                                        <IconButton icon={X} size="sm" label={t('common.cancel')} onClick={() => setEditing(null)} />
                                    </form>
                                ) : (
                                    <div>
                                        <span className="font-medium">{a.name}</span>
                                        {a.agent_version && <span className="ml-2 text-xs text-muted-foreground">v{a.agent_version}</span>}
                                    </div>
                                )}
                            </TableCell>
                            <TableCell>
                                <StatusBadge tone={online(a) ? 'good' : a.last_seen_at ? 'critical' : 'neutral'}>
                                    {online(a) ? t('edgeBoxes.online') : a.last_seen_at ? t('edgeBoxes.offline') : t('edgeBoxes.never_seen')}
                                </StatusBadge>
                            </TableCell>
                            <TableCell className="min-w-52">
                                <Select
                                    value={a.scope}
                                    onValueChange={(v) => update.mutate({ id: a.id, scope: v as EdgeAgentScope })}
                                >
                                    <SelectTrigger aria-label={t('edgeBoxes.scope_aria')} className="max-w-72">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="assigned">{t('edgeBoxes.scope_assigned')}</SelectItem>
                                        <SelectItem value="all">{t('edgeBoxes.scope_all')}</SelectItem>
                                    </SelectContent>
                                </Select>
                            </TableCell>
                            <TableCell className="text-right">{a.gateways}</TableCell>
                            <TableCell className="text-right">
                                {/* Gone while renaming: the closing menu would take the focus back from the field. */}
                                {editing !== a.id && <RowActions label={a.name} actions={[
                                    { id: 'rename', label: t('edgeBoxes.rename'), onSelect: () => { setEditing(a.id); setDraftName(a.name); } },
                                    { id: 'remove', label: t('edgeBoxes.remove_aria'), destructive: true, separatorBefore: true, onSelect: () => void askRemove(a) },
                                ]} />}
                            </TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            <p className="text-xs text-muted-foreground">
                {t(data.agents.length === 0 ? 'edgeBoxes.empty' : 'edgeBoxes.scope_all_hint')}
            </p>
        </div>
    );
}
