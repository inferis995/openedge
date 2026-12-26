import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { i3xApi, type I3XProperty } from '@/api/i3x';
import { HistoryPanel, type HistoryPoint } from '@/components/TagHistoryChart';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { SearchInput } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import i18n from '@/i18n';
import { confirmAction } from '@/lib/confirm';
import { driverLabel, formatScanRate } from '@/lib/gatewayDrivers';
import { Exchange } from './Exchange';
import { BASE, formatAt, formatValue, quality, type TreeNode } from './format';

/** The object chosen in the tree: what it is, then its children or its values. */
export function ObjectPane({ node, writeAllowed, onSelect }: { node: TreeNode; writeAllowed: boolean; onSelect: (n: TreeNode) => void }) {
    const { t } = useTranslation();
    const a = node.attributes ?? {};
    const { children, ...answer } = node;
    return (
        <div className="min-w-0">
            <div className="space-y-3 p-4">
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <h2 className="text-lg font-semibold">{node.name}</h2>
                    {a.enabled === false && <StatusBadge tone="neutral">{t('i3xPage.node_off')}</StatusBadge>}
                </div>
                <DetailList columns={2}>
                    <DetailItem label={t('i3xPage.col_id')}><span className="font-mono">{node.id}</span></DetailItem>
                    <DetailItem label={t('i3xPage.col_type')}>{node.type}</DetailItem>
                    {node.path && <DetailItem label={t('i3xPage.path')}>{node.path}</DetailItem>}
                    {a.driver_type && <DetailItem label={t('i3xPage.driver')}>{driverLabel(a.driver_type)}</DetailItem>}
                    {a.scan_rate_ms !== undefined && <DetailItem label={t('i3xPage.scan_rate')}>{formatScanRate(a.scan_rate_ms)}</DetailItem>}
                </DetailList>
            </div>
            {node.type === 'Equipment' ? <Properties key={node.id} equipmentId={node.id} writeAllowed={writeAllowed} /> : (
                <>
                    <div className="border-t p-4">
                        <h3 className="text-sm font-semibold">{t('i3xPage.children', { count: children.length })}</h3>
                        {children.length === 0 ? <p className="mt-2 text-sm text-muted-foreground">{t('i3xPage.no_children')}</p> : (
                            <ul className="mt-2 divide-y">
                                {children.map((c) => (
                                    <li key={c.id}>
                                        <button type="button" onClick={() => onSelect(c)} className="flex w-full flex-wrap items-baseline justify-between gap-x-4 py-2 text-left text-sm hover:underline">
                                            <span className="font-medium">{c.name}</span>
                                            <span className="font-mono text-xs text-muted-foreground">{c.id}</span>
                                        </button>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                    <Exchange path={`${BASE}/equipment`} answer={answer} note={t('i3xPage.only_this')} />
                </>
            )}
        </div>
    );
}

const PLACEHOLDER: Record<string, string> = { Boolean: 'true/false', Float: '0.0', Int32: '0' };

function Properties({ equipmentId, writeAllowed }: { equipmentId: string; writeAllowed: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const key = ['i3x', 'properties', equipmentId];
    const q = useQuery({ queryKey: key, queryFn: () => i3xApi.listEquipmentProperties(equipmentId), staleTime: 0 });
    const properties = q.data?.items ?? [];
    const [search, setSearch] = useState('');
    const [historyOf, setHistoryOf] = useState<I3XProperty | null>(null);
    const [editing, setEditing] = useState<string | null>(null);
    const [value, setValue] = useState('');
    const [writing, setWriting] = useState(false);
    const field = useRef<HTMLInputElement>(null);
    useEffect(() => {
        if (!editing) return;
        // The row's menu gives the focus back to its button as it closes: take it after that.
        const timer = setTimeout(() => field.current?.select(), 200);
        return () => clearTimeout(timer);
    }, [editing]);
    const needle = search.trim().toLowerCase();
    const shown = needle ? properties.filter((p) => p.name.toLowerCase().includes(needle) || p.id.toLowerCase().includes(needle)) : properties;

    const startEdit = (p: I3XProperty) => {
        setEditing(p.id);
        const cur = p.current?.value;
        setValue(cur !== null && cur !== undefined ? String(cur) : '');
    };
    const cancelEdit = () => { setEditing(null); setValue(''); };

    const write = async (p: I3XProperty) => {
        // This writes to live industrial equipment, and the field starts from
        // the current value: a stray Enter must not move an actuator. The
        // dialog focuses "Cancel" first, so a second one backs out.
        if (!(await confirmAction({
            title: t('ask.write_value', { value, name: p.name }),
            description: t('ask.write_value_desc'),
            confirmLabel: t('ask.write'),
            destructive: true,
        }))) return;

        setWriting(true);
        try {
            let coerced: unknown = value;
            if (p.dataType === 'Float' || p.dataType === 'Int32') {
                const n = Number(value);
                if (isNaN(n)) { toast.error(t('i3xPage.invalid_value', { type: p.dataType })); return; }
                coerced = n;
            } else if (p.dataType === 'Boolean') {
                const lower = value.trim().toLowerCase();
                if (!['true', 'false', '1', '0'].includes(lower)) {
                    toast.error(t('i3xPage.invalid_boolean'));
                    return;
                }
                coerced = lower === 'true' || lower === '1';
            }
            await i3xApi.writePropertyValue(p.id, coerced);
            toast.success(t('i3xPage.write_sent', { name: p.name, value }));
            cancelEdit();
            // The new value comes back from the plant with the next reading.
            setTimeout(() => void qc.invalidateQueries({ queryKey: key }), 1500);
        } catch {
            toast.error(t('i3xPage.write_error', { name: p.name }));
        } finally {
            setWriting(false);
        }
    };
    const onKey = (e: KeyboardEvent<HTMLInputElement>, p: I3XProperty) => {
        if (e.key === 'Enter') {
            // Or the same key would press the "Cancel" that the question focuses.
            e.preventDefault();
            void write(p);
        }
        if (e.key === 'Escape') cancelEdit();
    };

    return (
        <>
            <div className="border-t">
                <div className="flex flex-wrap items-center justify-between gap-3 p-4">
                    <h3 className="text-sm font-semibold">{t('i3xPage.properties', { count: properties.length })}</h3>
                    {properties.length > 0 && <SearchInput value={search} onValueChange={setSearch} placeholder={t('i3xPage.search_property')} />}
                </div>
                <QueryState isLoading={q.isLoading} error={q.data ? undefined : q.error} onRetry={() => void q.refetch()}>
                    {shown.length === 0 ? (
                        <p className="px-4 pb-6 text-sm text-muted-foreground">{properties.length ? t('i3xPage.no_match') : t('i3xPage.no_properties')}</p>
                    ) : (
                        <div className="max-sm:px-4 max-sm:pb-4">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('common.name')}</TableHead>
                                        <TableHead>{t('i3xPage.col_type')}</TableHead>
                                        <TableHead className="text-right">{t('i3xPage.col_live_value')}</TableHead>
                                        <TableHead>{t('i3xPage.col_quality')}</TableHead>
                                        <TableHead>{t('i3xPage.col_timestamp')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {shown.map((p) => {
                                        const state = p.current && quality(p.current.quality);
                                        const actions = [
                                            ...(p.historize ? [{ id: 'history', label: t('i3xPage.history'), onSelect: () => setHistoryOf(p) }] : []),
                                            ...(writeAllowed ? [{ id: 'write', label: t('i3xPage.write'), onSelect: () => startEdit(p) }] : []),
                                        ];
                                        return (
                                            <TableRow key={p.id}>
                                                <TableCell>
                                                    <div className="min-w-0">
                                                        <p className="break-words font-medium">{p.name}</p>
                                                        <p className="font-mono text-xs text-muted-foreground">{p.id}</p>
                                                    </div>
                                                </TableCell>
                                                <TableCell className="text-muted-foreground">{p.dataType}</TableCell>
                                                <TableCell className="text-right">
                                                    {editing === p.id && writeAllowed ? (
                                                        <div className="ml-auto flex w-40 flex-wrap justify-end gap-1">
                                                            <Input ref={field} value={value} disabled={writing} aria-label={t('i3xPage.write_to', { name: p.name })}
                                                                placeholder={PLACEHOLDER[p.dataType] ?? t('i3xPage.text_placeholder')} className="h-8 text-right"
                                                                onChange={(e) => setValue(e.target.value)} onKeyDown={(e) => onKey(e, p)} />
                                                            <Button size="sm" variant="ghost" disabled={writing} onClick={cancelEdit}>{t('common.cancel')}</Button>
                                                            <Button size="sm" disabled={writing} onClick={() => void write(p)}>{t('ask.write')}</Button>
                                                        </div>
                                                    ) : <span className="font-semibold tabular-nums">{formatValue(p.current?.value)}</span>}
                                                </TableCell>
                                                <TableCell>{state ? <StatusBadge tone={state.tone}>{t(state.key)}</StatusBadge> : <span className="text-muted-foreground">{t('i3xPage.no_data')}</span>}</TableCell>
                                                <TableCell className="whitespace-nowrap">{formatAt(p.current?.timestamp)}</TableCell>
                                                <TableCell>{actions.length > 0 && <RowActions label={p.name} actions={actions} />}</TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </div>
            {q.data && <Exchange path={`${BASE}/equipment/${equipmentId}/properties`} answer={q.data} />}
            {historyOf && <HistoryDialog property={historyOf} onClose={() => setHistoryOf(null)} />}
        </>
    );
}

function HistoryDialog({ property, onClose }: { property: I3XProperty; onClose: () => void }) {
    const { t } = useTranslation();
    const fetchData = useCallback(async (rangeHours: number): Promise<HistoryPoint[]> => {
        const to = new Date();
        const from = new Date(to.getTime() - rangeHours * 3600_000);
        const res = await i3xApi.getPropertyHistory(property.id, from.toISOString(), to.toISOString(), 500);
        return (res.items ?? []).map((p) => ({
            t: new Date(p.timestamp).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }),
            v: p.value,
        }));
    }, [property.id]);
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{t('i3xPage.history_of', { name: property.name })}</DialogTitle>
                    <DialogDescription><span className="break-all font-mono text-xs">GET {BASE}/properties/{property.id}/history</span></DialogDescription>
                </DialogHeader>
                <HistoryPanel title={property.name} fetchData={fetchData} chartId={`i3xHist-${property.id}`} height={240} />
            </DialogContent>
        </Dialog>
    );
}
