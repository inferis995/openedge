import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { protocolServersApi, type RequestLog } from '@/api/protocolServers';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { fmtNum } from '@/lib/mesFormat';

const useClock = () => {
    const { i18n } = useTranslation();
    return (at: string) => new Date(at).toLocaleTimeString(i18n.language);
};

/** What each server is doing now: reachable where, asked what, by whom. */
export function StatusTab({ onOpenSettings }: { onOpenSettings?: () => void }) {
    const { t } = useTranslation();
    const clock = useClock();
    const q = useQuery({ queryKey: ['protocol-servers', 'status'], queryFn: protocolServersApi.status, refetchInterval: 5000 });
    const d = q.data;
    const st = d?.status;
    const bacnet = st?.bacnet;
    const opcua = st?.opcua;
    const bacnetStats = bacnet?.stats;
    const opcuaStats = opcua?.stats;
    return (
        <QueryState isLoading={q.isLoading} error={d ? undefined : q.error} onRetry={() => void q.refetch()}>
            <div className="space-y-6">
                {d && !d.reported && (d.bacnet_enabled || d.opcua_enabled) && (
                    <Alert><AlertDescription>{t('protocolServers.status.not_reported')}</AlertDescription></Alert>
                )}
                <ServerCard title="BACnet/IP" enabled={!!d?.bacnet_enabled} running={bacnet?.running} error={bacnet?.error} onOpenSettings={onOpenSettings}>
                    {bacnet?.running && (
                        <DetailList columns={2}>
                            <DetailItem label={t('protocolServers.status.address')}><span className="font-mono">{bacnet.address}</span></DetailItem>
                            <DetailItem label={t('protocolServers.status.device')}><span className="font-mono">{bacnet.device}</span></DetailItem>
                            <DetailItem label={t('protocolServers.status.objects')}>{fmtNum(bacnet.objects)}</DetailItem>
                            {bacnetStats && (['requests', 'errors', 'writes', 'writes_refused', 'cov_subscriptions', 'rate_limited'] as const).map((k) => (
                                <DetailItem key={k} label={t(`protocolServers.status.${k}`)}>{fmtNum(bacnetStats[k])}</DetailItem>
                            ))}
                        </DetailList>
                    )}
                    {bacnetStats && (
                        <>
                            <Part title={t('protocolServers.status.clients')} empty={bacnetStats.clients.length ? undefined : t('protocolServers.status.no_clients')}
                                head={[t('protocolServers.status.address'), t('protocolServers.status.last_seen'), t('protocolServers.status.requests')]}>
                                {bacnetStats.clients.slice(0, 10).map((c) => (
                                    <TableRow key={c.address}>
                                        <TableCell className="font-mono">{c.address}</TableCell>
                                        <TableCell>{clock(c.last_seen)}</TableCell>
                                        <TableCell className="text-right">{fmtNum(c.requests)}</TableCell>
                                    </TableRow>
                                ))}
                            </Part>
                            <Recent rows={bacnetStats.recent} />
                        </>
                    )}
                </ServerCard>
                <ServerCard title="OPC UA" enabled={!!d?.opcua_enabled} running={opcua?.running} error={opcua?.error} onOpenSettings={onOpenSettings}>
                    {opcua?.running && (
                        <DetailList columns={2}>
                            <DetailItem label={t('protocolServers.status.address')}>
                                <div>{opcua.endpoints?.map((e) => <p key={e} className="break-all font-mono">{e}</p>)}</div>
                            </DetailItem>
                            <DetailItem label={t('protocolServers.status.variables')}>{fmtNum(opcua.variables)}</DetailItem>
                            {opcuaStats && (['reads', 'writes', 'writes_refused', 'login_failures', 'rate_limited'] as const).map((k) => (
                                <DetailItem key={k} label={t(`protocolServers.status.${k}`)}>{fmtNum(opcuaStats[k])}</DetailItem>
                            ))}
                        </DetailList>
                    )}
                    {opcuaStats && (
                        <>
                            <Part title={t('protocolServers.status.sessions')} empty={opcuaStats.sessions.length ? undefined : t('protocolServers.status.no_sessions')}
                                head={[t('protocolServers.users.username'), t('protocolServers.status.address'), t('protocolServers.users.rights'), t('protocolServers.status.requests')]}>
                                {opcuaStats.sessions.map((s, i) => (
                                    <TableRow key={i}>
                                        <TableCell className="font-medium">{s.user}</TableCell>
                                        <TableCell className="font-mono">{s.remote}</TableCell>
                                        <TableCell>{s.can_write ? t('protocolServers.users.can_write') : t('protocolServers.users.read_only')}</TableCell>
                                        <TableCell className="text-right">{fmtNum(s.requests)}</TableCell>
                                    </TableRow>
                                ))}
                            </Part>
                            <Recent rows={opcuaStats.recent} />
                        </>
                    )}
                </ServerCard>
                {st && (
                    <p className="text-xs text-muted-foreground">
                        {t('protocolServers.status.node', { node: st.node })} {t(`protocolServers.status.role_${st.role}`, { defaultValue: st.role })}
                    </p>
                )}
            </div>
        </QueryState>
    );
}

function ServerCard({ title, enabled, running, error, onOpenSettings, children }: {
    title: string; enabled: boolean; running?: boolean; error?: string; onOpenSettings?: () => void; children: ReactNode;
}) {
    const { t } = useTranslation();
    const state = !enabled ? 'off' : running ? 'running' : error ? 'error' : 'not_running';
    return (
        <SettingsCard title={title}
            actions={<StatusBadge tone={state === 'off' ? 'neutral' : state === 'running' ? 'good' : 'critical'}>{t(`protocolServers.status.${state}`)}</StatusBadge>}>
            {enabled ? (
                <div className="space-y-6">
                    {!running && <p className="break-words text-sm text-muted-foreground">{error || t('protocolServers.status.not_running_desc')}</p>}
                    {children}
                </div>
            ) : (
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="text-sm text-muted-foreground">{t('protocolServers.status.off_desc')}</p>
                    {onOpenSettings && <Button variant="outline" size="sm" onClick={onOpenSettings}>{t('protocolServers.status.open_settings')}</Button>}
                </div>
            )}
        </SettingsCard>
    );
}

/** A small table inside a server's card; its last column is a number unless `lastText`. */
function Part({ title, head, empty, lastText, children }: { title: string; head: string[]; empty?: string; lastText?: boolean; children: ReactNode }) {
    return (
        <div className="space-y-2">
            <h3 className="text-sm font-semibold">{title}</h3>
            {empty ? <p className="text-sm text-muted-foreground">{empty}</p> : (
                <Table>
                    <TableHeader>
                        <TableRow>
                            {head.map((h, i) => <TableHead key={h} className={!lastText && i === head.length - 1 ? 'text-right' : undefined}>{h}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>{children}</TableBody>
                </Table>
            )}
        </div>
    );
}

function Recent({ rows }: { rows?: RequestLog[] }) {
    const { t } = useTranslation();
    const clock = useClock();
    return (
        <Part title={t('protocolServers.status.recent')} empty={rows?.length ? undefined : t('protocolServers.status.no_requests')} lastText
            head={[t('protocolServers.status.at'), t('protocolServers.status.from'), t('protocolServers.status.service'), t('protocolServers.status.result')]}>
            {[...(rows ?? [])].reverse().slice(0, 20).map((r, i) => (
                <TableRow key={i}>
                    <TableCell className="whitespace-nowrap">{clock(r.at)}</TableCell>
                    <TableCell>
                        <div>
                            {r.user && <p className="font-medium">{r.user}</p>}
                            <p className="font-mono text-xs text-muted-foreground">{r.from}</p>
                        </div>
                    </TableCell>
                    <TableCell>
                        <div>
                            <p>{r.service}</p>
                            {(r.object ?? r.node) && <p className="break-all font-mono text-xs text-muted-foreground">{r.object ?? r.node}</p>}
                        </div>
                    </TableCell>
                    <TableCell>{r.result === 'ok' ? 'ok' : <StatusBadge tone="warning">{r.result}</StatusBadge>}</TableCell>
                </TableRow>
            ))}
        </Part>
    );
}
