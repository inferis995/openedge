import { useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { ChevronDown, Clock, Pencil, Plus, Trash2, Users } from '@/components/icons';

import {
    shiftsApi, Shift, ShiftAssignment, CreateShiftDto, WEEKDAY_LABELS,
} from '@/api/shifts';
import { usersApi } from '@/api/users';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { toLocalInput } from '@/lib/mesFormat';
import i18n from '@/i18n';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores/useAuthStore';
import ShiftCalendar from '@/components/shifts/ShiftCalendar';
import { PageHeader } from '@/components/ui/page-header';
import { NativeSelect } from '@/components/ui/native-select';

// Monday first, like the calendar; the server counts from Sunday = 0.
const WEEK = [1, 2, 3, 4, 5, 6, 0];

/** "Lun-Ven", "Sab-Dom", "Tutti i giorni", otherwise the days one by one. */
const formatWeekdays = (weekdays: number[]): string => {
    const days = WEEK.filter((d) => weekdays.includes(d));
    if (days.length === 0) return '–';
    if (days.length === 7) return i18n.t('shiftsPage.every_day');
    if (days.join() === '1,2,3,4,5') return i18n.t('shiftsPage.mon_fri');
    if (days.join() === '6,0') return i18n.t('shiftsPage.sat_sun');
    return days.map((d) => i18n.t(`shiftsPage.wd_${d}`, { defaultValue: WEEKDAY_LABELS[d] })).join(', ');
};

/** How long a shift lasts, in hours; one that ends before it starts goes past midnight. */
const shiftHours = (s: Shift): number => {
    const min = (v: string) => { const [h, m] = v.split(':').map(Number); return (h || 0) * 60 + (m || 0); };
    const len = min(s.end_time) - min(s.start_time);
    return (len > 0 ? len : len + 1440) / 60;
};

/** "2026-12-24" as people write it. The day has no hour: read as UTC, written as UTC. */
const formatDay = (day?: string | null) =>
    day ? new Date(day.slice(0, 10)).toLocaleDateString(i18n.language, { dateStyle: 'medium', timeZone: 'UTC' }) : '–';

const ShiftsPage = () => {
    const { t } = useTranslation();
    const { isGlobalAdmin } = useAuthStore();
    const qc = useQueryClient();

    const { data: shifts = [], isLoading, error: listError, refetch: refetchList } = useQuery({
        queryKey: ['shifts'],
        queryFn: shiftsApi.list,
    });

    // The shift's form, for a new one and for a change.
    const [editorOpen, setEditorOpen] = useState(false);
    const [editingId, setEditingId] = useState<number | null>(null);
    const [name, setName] = useState('');
    const [startTime, setStartTime] = useState('06:00');
    const [endTime, setEndTime] = useState('14:00');
    const [weekdays, setWeekdays] = useState<number[]>([1, 2, 3, 4, 5]);
    const [active, setActive] = useState(true);

    const openCreate = () => {
        setEditingId(null);
        setName('');
        setStartTime('06:00');
        setEndTime('14:00');
        setWeekdays([1, 2, 3, 4, 5]);
        setActive(true);
        setEditorOpen(true);
    };
    const openEdit = (s: Shift) => {
        setEditingId(s.id);
        setName(s.name);
        setStartTime(s.start_time);
        setEndTime(s.end_time);
        setWeekdays(s.weekdays);
        setActive(s.active);
        setEditorOpen(true);
    };
    const toggleWeekday = (d: number) => {
        setWeekdays((cur) => cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d].sort((a, b) => a - b));
    };

    const saveMutation = useMutation({
        mutationFn: async () => {
            const data: CreateShiftDto = { name, start_time: startTime, end_time: endTime, weekdays, active };
            if (editingId !== null) await shiftsApi.update(editingId, data);
            else await shiftsApi.create(data);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['shifts'] });
            showApiSuccess(t('shiftsPage.saved'));
            setEditorOpen(false);
        },
        onError: (e) => showApiError(e, t('shiftsPage.save_failed')),
    });

    const deleteMutation = useMutation({
        mutationFn: (id: number) => shiftsApi.delete(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['shifts'] });
            showApiSuccess(t('shiftsPage.deleted'));
        },
        onError: (e) => showApiError(e, t('shiftsPage.delete_failed')),
    });

    const handleDelete = async (s: Shift) => {
        if (await confirmAction({ title: i18n.t('ask.delete_named', { name: s.name }), description: i18n.t('ask.delete_shift_desc'), destructive: true })) {
            deleteMutation.mutate(s.id);
        }
    };

    // Ready-made patterns: the three or four shift systems nearly every
    // plant uses, created in one go instead of typed in shift by shift.
    const TEMPLATES: Record<string, { key: string; start: string; end: string; days: number[] }[]> = {
        three_weekdays: [
            { key: 'morning', start: '06:00', end: '14:00', days: [1, 2, 3, 4, 5] },
            { key: 'afternoon', start: '14:00', end: '22:00', days: [1, 2, 3, 4, 5] },
            { key: 'night', start: '22:00', end: '06:00', days: [1, 2, 3, 4, 5] },
        ],
        two_weekdays: [
            { key: 'morning', start: '06:00', end: '14:00', days: [1, 2, 3, 4, 5] },
            { key: 'afternoon', start: '14:00', end: '22:00', days: [1, 2, 3, 4, 5] },
        ],
        day: [{ key: 'day', start: '08:00', end: '17:00', days: [1, 2, 3, 4, 5] }],
        continuous_3x8: [
            { key: 'morning', start: '06:00', end: '14:00', days: [0, 1, 2, 3, 4, 5, 6] },
            { key: 'afternoon', start: '14:00', end: '22:00', days: [0, 1, 2, 3, 4, 5, 6] },
            { key: 'night', start: '22:00', end: '06:00', days: [0, 1, 2, 3, 4, 5, 6] },
        ],
        continuous_2x12: [
            { key: 'day12', start: '07:00', end: '19:00', days: [0, 1, 2, 3, 4, 5, 6] },
            { key: 'night12', start: '19:00', end: '07:00', days: [0, 1, 2, 3, 4, 5, 6] },
        ],
    };
    const applyTemplate = async (id: string) => {
        const list = TEMPLATES[id];
        if (!list || !(await confirmAction({
            title: t('shiftsPage.tpl_confirm', { name: t(`shiftsPage.tpl_${id}`) }),
            description: t('shiftsPage.tpl_confirm_desc', { count: list.length }),
            confirmLabel: t('shiftsPage.tpl_apply'),
        }))) return;
        try {
            for (const s of list) {
                await shiftsApi.create({ name: t(`shiftsPage.tpl_name_${s.key}`), start_time: s.start, end_time: s.end, weekdays: s.days, active: true });
            }
            showApiSuccess(t('shiftsPage.saved'));
        } catch (e) {
            showApiError(e, t('shiftsPage.save_failed'));
        } finally {
            void qc.invalidateQueries({ queryKey: ['shifts'] });
        }
    };

    // The operators have a dialog of their own.
    const [assignShift, setAssignShift] = useState<Shift | null>(null);

    const templateMenu = (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button variant="outline">{t('shiftsPage.tpl_pick')} <ChevronDown size={16} aria-hidden /></Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                {Object.keys(TEMPLATES).map((id) => (
                    <DropdownMenuItem key={id} onSelect={() => void applyTemplate(id)}>{t(`shiftsPage.tpl_${id}`)}</DropdownMenuItem>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    );

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('shiftsPage.title')}
                description={t('shiftsPage.subtitle')}
                secondaryActions={shifts.length > 0 ? templateMenu : undefined}
                actions={<Button onClick={openCreate}><Plus size={16} /> {t('shiftsPage.new')}</Button>}
            />

            {isLoading ? <PageSkeleton variant="table" rows={4} />
                : listError ? <ErrorState error={listError} onRetry={() => void refetchList()} />
                    : shifts.length === 0 ? (
                        <Card>
                            <EmptyState
                                icon={Clock}
                                title={t('empty.shifts_title')}
                                description={t('empty.shifts_desc')}
                                action={<div className="flex flex-wrap justify-center gap-2">
                                    {templateMenu}
                                    <Button variant="outline" onClick={openCreate}>{t('empty.shifts_create')}</Button>
                                </div>}
                            />
                        </Card>
                    ) : (
                        <>
                            <ShiftCalendar shifts={shifts} onSelect={(s) => { if (!s.platform || isGlobalAdmin()) openEdit(s); }} />

                            <Card className="overflow-hidden">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('shiftsPage.shift')}</TableHead>
                                            <TableHead>{t('shiftsPage.hours')}</TableHead>
                                            <TableHead className="text-right">{t('shiftsPage.duration')}</TableHead>
                                            <TableHead>{t('shiftsPage.days')}</TableHead>
                                            <TableHead>{t('shiftsPage.status')}</TableHead>
                                            <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {shifts.map((s) => {
                                            // A platform default is changed by the platform administrator; an
                                            // organization overrides it by creating its own shifts.
                                            const editable = !s.platform || isGlobalAdmin();
                                            return (
                                                <TableRow key={s.id} className={cn(!s.active && 'text-muted-foreground')}>
                                                    <TableCell>
                                                        <span className="inline-flex flex-wrap items-center gap-2">
                                                            <span className="font-medium">{s.name}</span>
                                                            {s.platform && <Badge variant="muted" title={t('shiftsPage.platform_hint')}>{t('shiftsPage.platform')}</Badge>}
                                                        </span>
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap">
                                                        <span>{s.start_time}–{s.end_time}{s.wraps && <span className="text-muted-foreground"> {t('shiftsPage.next_day')}</span>}</span>
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap text-right">
                                                        <span>{shiftHours(s).toLocaleString(i18n.language, { maximumFractionDigits: 1 })} <span className="text-muted-foreground">h</span></span>
                                                    </TableCell>
                                                    <TableCell>{formatWeekdays(s.weekdays)}</TableCell>
                                                    <TableCell><StatusBadge tone={s.active ? 'good' : 'neutral'}>{t(s.active ? 'shiftsPage.active' : 'shiftsPage.inactive')}</StatusBadge></TableCell>
                                                    <TableCell>
                                                        <RowActions label={s.name} actions={[
                                                            { id: 'operators', label: t('shiftsPage.operators'), icon: Users, onSelect: () => setAssignShift(s) },
                                                            ...(editable ? [
                                                                { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => openEdit(s) },
                                                                { id: 'delete', label: t('common.delete'), icon: Trash2, onSelect: () => void handleDelete(s), destructive: true, separatorBefore: true },
                                                            ] : []),
                                                        ]} />
                                                    </TableCell>
                                                </TableRow>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </Card>
                        </>
                    )}

            <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{editingId !== null ? t('shiftsPage.edit_title') : t('shiftsPage.new')}</DialogTitle>
                        <DialogDescription>{t('shiftsPage.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-4">
                        <Field label={t('common.name')} htmlFor="sh-name">
                            <Input id="sh-name" value={name} onChange={(e) => setName(e.target.value)}
                                placeholder={t('shiftsPage.name_placeholder')} />
                        </Field>
                        <div className="grid grid-cols-2 gap-4">
                            <Field label={t('shiftsPage.start')} htmlFor="sh-start">
                                <Input id="sh-start" type="time" value={startTime} onChange={(e) => setStartTime(e.target.value)} />
                            </Field>
                            <Field label={t('shiftsPage.end')} htmlFor="sh-end">
                                <Input id="sh-end" type="time" value={endTime} onChange={(e) => setEndTime(e.target.value)} />
                            </Field>
                        </div>
                        <div className="grid gap-1.5">
                            <span id="sh-days" className="text-sm font-medium leading-none">{t('shiftsPage.weekdays')}</span>
                            <div role="group" aria-labelledby="sh-days" className="grid grid-cols-7 overflow-hidden rounded-md border border-input/80">
                                {WEEK.map((d) => {
                                    const sel = weekdays.includes(d);
                                    return (
                                        <button key={d} type="button" aria-pressed={sel} onClick={() => toggleWeekday(d)}
                                            className={cn('h-10 border-r border-input/50 text-sm transition-colors last:border-r-0 focus-visible:-outline-offset-2',
                                                sel ? 'bg-primary font-medium text-primary-foreground' : 'bg-card hover:bg-accent')}>
                                            {t(`shiftsPage.wd_${d}`, { defaultValue: WEEKDAY_LABELS[d] })}
                                        </button>
                                    );
                                })}
                            </div>
                        </div>
                        <div className="flex items-center gap-2.5">
                            <Switch id="sh-active" checked={active} onCheckedChange={setActive} />
                            <Label htmlFor="sh-active" className="cursor-pointer">{t('shiftsPage.active_label')}</Label>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEditorOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => saveMutation.mutate()} disabled={!name.trim() || saveMutation.isPending}>
                            {saveMutation.isPending ? t('shiftsPage.saving') : (editingId !== null ? t('common.save') : t('shiftsPage.create'))}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <AssignmentsDialog
                shift={assignShift}
                onClose={() => setAssignShift(null)}
            />
        </div>
    );
};

/** Who works a shift, and from when to when. */
const AssignmentsDialog = ({ shift, onClose }: { shift: Shift | null; onClose: () => void }) => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: assignments = [], refetch } = useQuery({
        queryKey: ['shift-assignments', shift?.id],
        queryFn: () => shift ? shiftsApi.listAssignments(shift.id) : Promise.resolve([]),
        enabled: !!shift,
    });
    const { data: users = [] } = useQuery({
        queryKey: ['users'],
        queryFn: usersApi.list,
    });

    const [selectedUserID, setSelectedUserID] = useState<string>('');
    const [validFrom, setValidFrom] = useState<string>(() => toLocalInput(new Date()).slice(0, 10));
    const [validTo, setValidTo] = useState<string>('');

    const addMutation = useMutation({
        mutationFn: async () => {
            if (!shift) return;
            await shiftsApi.createAssignment(shift.id, {
                user_id: parseInt(selectedUserID, 10),
                valid_from: validFrom,
                valid_to: validTo || null,
            });
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['shift-assignments', shift?.id] });
            refetch();
            setSelectedUserID('');
            setValidTo('');
            showApiSuccess(t('shiftsPage.assigned'));
        },
        onError: (e) => showApiError(e, t('shiftsPage.assign_failed')),
    });

    const removeMutation = useMutation({
        mutationFn: (aid: number) => shiftsApi.deleteAssignment(aid),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['shift-assignments', shift?.id] });
            refetch();
            showApiSuccess(t('shiftsPage.assignment_removed'));
        },
        onError: (e) => showApiError(e, t('shiftsPage.remove_failed')),
    });

    if (!shift) return null;

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('shiftsPage.operators_title', { name: shift.name })}</DialogTitle>
                    <DialogDescription>{t('shiftsPage.operators_desc')}</DialogDescription>
                </DialogHeader>

                {assignments.length === 0 ? (
                    <p className="border-y py-4 text-sm text-muted-foreground">{t('shiftsPage.no_operators')}</p>
                ) : (
                    <div className="max-h-72 overflow-auto sm:rounded-lg sm:border">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('shiftsPage.operator')}</TableHead>
                                    <TableHead>{t('shiftsPage.from')}</TableHead>
                                    <TableHead>{t('shiftsPage.to')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {assignments.map((a: ShiftAssignment) => (
                                    <TableRow key={a.id}>
                                        <TableCell>
                                            <span><span className="font-medium">{a.full_name || a.username}</span>
                                                {a.full_name && <span className="ml-2 text-muted-foreground">{a.username}</span>}</span>
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap">{formatDay(a.valid_from)}</TableCell>
                                        <TableCell className={cn('whitespace-nowrap', !a.valid_to && 'text-muted-foreground')}>{formatDay(a.valid_to)}</TableCell>
                                        <TableCell className="text-right">
                                            <IconButton size="sm" icon={Trash2} label={t('shiftsPage.remove_operator', { name: a.full_name || a.username })}
                                                onClick={() => removeMutation.mutate(a.id)} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}

                <div className="space-y-3">
                    <h3 className="text-sm font-semibold">{t('shiftsPage.add_operator')}</h3>
                    <div className="grid grid-cols-2 items-end gap-3 sm:grid-cols-[minmax(0,1fr)_auto_auto_auto]">
                        <Field label={t('shiftsPage.user')} htmlFor="asg-user" className="max-sm:col-span-2">
                            <NativeSelect id="asg-user" value={selectedUserID} onChange={(e) => setSelectedUserID(e.target.value)} className="w-full">
                                <option value="">{t('shiftsPage.select_placeholder')}</option>
                                {users.map((u) => (
                                    <option key={u.id} value={u.id}>{u.username} {u.full_name ? `(${u.full_name})` : ''}</option>
                                ))}
                            </NativeSelect>
                        </Field>
                        <Field label={t('shiftsPage.from')} htmlFor="asg-from">
                            <Input id="asg-from" type="date" value={validFrom} onChange={(e) => setValidFrom(e.target.value)} />
                        </Field>
                        <Field label={t('shiftsPage.to')} htmlFor="asg-to" optional>
                            <Input id="asg-to" type="date" value={validTo} onChange={(e) => setValidTo(e.target.value)} />
                        </Field>
                        <Button variant="outline" className="max-sm:col-span-2" onClick={() => addMutation.mutate()}
                            disabled={!selectedUserID || addMutation.isPending}>
                            {t('shiftsPage.assign')}
                        </Button>
                    </div>
                </div>
            </DialogContent>
        </Dialog>
    );
};

export default ShiftsPage;
