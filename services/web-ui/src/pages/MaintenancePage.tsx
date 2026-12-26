import { useMemo, useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { BellOff, Pencil, Plus, Trash2, Wrench } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { maintenanceApi, MaintenanceWindow, CreateMaintenanceDto } from '@/api/maintenance';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { RowActions } from '@/components/table/RowActions';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';

// The datetime-local inputs work on the local clock, the API wants UTC
// (RFC 3339): converted by hand, so an edit does not move the window.
const toLocalInput = (iso: string) => {
    const d = new Date(iso);
    const pad = (n: number) => `${n}`.padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
};
const fromLocalInput = (s: string) => new Date(s).toISOString();

const formatDateTime = (iso: string) =>
    new Date(iso).toLocaleString(i18n.language, {
        weekday: 'short', day: 'numeric', month: 'short', year: 'numeric',
        hour: '2-digit', minute: '2-digit',
    });

type State = 'active' | 'scheduled' | 'ended';
const stateOf = (w: MaintenanceWindow): State => (w.active ? 'active' : new Date(w.start_at) > new Date() ? 'scheduled' : 'ended');
const ORDER: Record<State, number> = { active: 0, scheduled: 1, ended: 2 };

/** In progress first, then the next ones by date, then the past from the latest. */
const byRelevance = (a: MaintenanceWindow, b: MaintenanceWindow) => {
    const sa = stateOf(a), sb = stateOf(b);
    if (sa !== sb) return ORDER[sa] - ORDER[sb];
    const d = Date.parse(a.start_at) - Date.parse(b.start_at);
    return sa === 'ended' ? -d : d;
};

const MaintenancePage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: windows = [], isLoading, error: listError, refetch: refetchList } = useQuery({
        queryKey: ['maintenance'],
        queryFn: () => maintenanceApi.list(false),
    });

    const [editorOpen, setEditorOpen] = useState(false);
    const [editingId, setEditingId] = useState<number | null>(null);
    const [title, setTitle] = useState('');
    const [startAt, setStartAt] = useState('');
    const [endAt, setEndAt] = useState('');
    const [reason, setReason] = useState('');

    const openCreate = () => {
        setEditingId(null);
        setTitle('');
        // From now, for an hour: what it usually is. The inputs are on the
        // local clock, the API gets UTC on save.
        const now = new Date();
        const oneHour = new Date(now.getTime() + 60 * 60_000);
        setStartAt(toLocalInput(now.toISOString()));
        setEndAt(toLocalInput(oneHour.toISOString()));
        setReason('');
        setEditorOpen(true);
    };

    const openEdit = (w: MaintenanceWindow) => {
        setEditingId(w.id);
        setTitle(w.title);
        setStartAt(toLocalInput(w.start_at));
        setEndAt(toLocalInput(w.end_at));
        setReason(w.reason ?? '');
        setEditorOpen(true);
    };

    const saveMutation = useMutation({
        mutationFn: async () => {
            const data: CreateMaintenanceDto = {
                title,
                start_at: fromLocalInput(startAt),
                end_at: fromLocalInput(endAt),
                reason: reason.trim() || undefined,
            };
            if (editingId !== null) await maintenanceApi.update(editingId, data);
            else await maintenanceApi.create(data);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['maintenance'] });
            showApiSuccess(t('maintenancePage.saved'));
            setEditorOpen(false);
        },
        onError: (e) => showApiError(e, t('maintenancePage.save_failed')),
    });

    const deleteMutation = useMutation({
        mutationFn: (id: number) => maintenanceApi.delete(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['maintenance'] });
            showApiSuccess(t('maintenancePage.deleted'));
        },
        onError: (e) => showApiError(e, t('maintenancePage.delete_failed')),
    });

    const handleDelete = async (w: MaintenanceWindow) => {
        if (await confirmAction({ title: i18n.t('ask.delete_named', { name: w.title }), destructive: true })) {
            deleteMutation.mutate(w.id);
        }
    };

    const sorted = useMemo(() => [...windows].sort(byRelevance), [windows]);
    const activeNow = windows.filter((w) => w.active);

    const noTime = !startAt || !endAt;
    // Both on the same local clock: they compare as they are written.
    const backwards = !noTime && endAt <= startAt;

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('maintenancePage.title')}
                description={t('maintenancePage.subtitle')}
                actions={<Button onClick={openCreate}><Plus size={16} /> {t('maintenancePage.new')}</Button>}
            />

            {activeNow.length > 0 && (
                <Alert variant="warning">
                    <BellOff />
                    <AlertTitle>{t('maintenancePage.active_now')}</AlertTitle>
                    <AlertDescription>
                        {activeNow.map((w) => (
                            <p key={w.id}>{w.title}, {t('maintenancePage.until', { when: formatDateTime(w.end_at) })}</p>
                        ))}
                    </AlertDescription>
                </Alert>
            )}

            {isLoading ? <PageSkeleton variant="table" rows={4} />
                : listError ? <ErrorState error={listError} onRetry={() => void refetchList()} />
                    : windows.length === 0 ? (
                        <Card>
                            <EmptyState icon={Wrench} title={t('maintenancePage.empty')} description={t('maintenancePage.empty_hint')}
                                action={<Button variant="outline" onClick={openCreate}><Plus size={16} /> {t('maintenancePage.new')}</Button>} />
                        </Card>
                    ) : (
                        <Card className="overflow-hidden">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('maintenancePage.work')}</TableHead>
                                        <TableHead>{t('maintenancePage.from')}</TableHead>
                                        <TableHead>{t('maintenancePage.to')}</TableHead>
                                        <TableHead>{t('maintenancePage.status')}</TableHead>
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {sorted.map((w) => {
                                        const state = stateOf(w);
                                        return (
                                            <TableRow key={w.id} className={cn(state === 'ended' && 'text-muted-foreground')}>
                                                <TableCell>
                                                    <div className="min-w-0">
                                                        <div className="font-medium">{w.title}</div>
                                                        {w.reason && <div className="text-sm text-muted-foreground">{w.reason}</div>}
                                                    </div>
                                                </TableCell>
                                                <TableCell className="sm:whitespace-nowrap">{formatDateTime(w.start_at)}</TableCell>
                                                <TableCell className="sm:whitespace-nowrap">{formatDateTime(w.end_at)}</TableCell>
                                                <TableCell>
                                                    <StatusBadge tone={state === 'active' ? 'info' : 'neutral'} dot={state !== 'ended'}
                                                        className={state === 'scheduled' ? 'text-foreground' : undefined}>
                                                        {t(`maintenancePage.status_${state}`)}
                                                    </StatusBadge>
                                                </TableCell>
                                                <TableCell>
                                                    <RowActions label={w.title} actions={[
                                                        { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => openEdit(w) },
                                                        { id: 'delete', label: t('common.delete'), icon: Trash2, onSelect: () => void handleDelete(w), destructive: true, separatorBefore: true },
                                                    ]} />
                                                </TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </Card>
                    )}

            <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
                <DialogContent className="max-w-xl">
                    <DialogHeader>
                        <DialogTitle>{editingId !== null ? t('maintenancePage.edit_title') : t('maintenancePage.new_title')}</DialogTitle>
                        <DialogDescription>{t('maintenancePage.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-4">
                        <Field label={t('maintenancePage.work')} htmlFor="mw-title">
                            <Input id="mw-title" value={title} onChange={(e) => setTitle(e.target.value)}
                                placeholder={t('maintenancePage.title_placeholder')} />
                        </Field>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('maintenancePage.from')} htmlFor="mw-start">
                                <Input id="mw-start" type="datetime-local" value={startAt} onChange={(e) => setStartAt(e.target.value)} />
                            </Field>
                            <Field label={t('maintenancePage.to')} htmlFor="mw-end" error={backwards && t('maintenancePage.end_before_start')}>
                                <Input id="mw-end" type="datetime-local" value={endAt} onChange={(e) => setEndAt(e.target.value)} />
                            </Field>
                        </div>
                        <Field label={t('maintenancePage.reason')} htmlFor="mw-reason" optional>
                            <Input id="mw-reason" value={reason} onChange={(e) => setReason(e.target.value)}
                                placeholder={t('maintenancePage.reason_placeholder')} />
                        </Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEditorOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => saveMutation.mutate()} disabled={!title.trim() || noTime || backwards || saveMutation.isPending}>
                            {saveMutation.isPending ? t('maintenancePage.saving') : (editingId !== null ? t('common.save') : t('common.create'))}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default MaintenancePage;
