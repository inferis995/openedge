import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { bacnetApi, BacnetSchedule, ScheduleDoc, ScheduleException, ScheduleTimeValue } from '@/api/bacnet';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { CalendarDays, Plus, RefreshCw, Save, X } from '@/components/icons';

interface Props {
  gatewayId: number;
  device: number;
  deviceName: string;
  open: boolean;
  onClose: () => void;
}

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const;

function errorText(e: unknown): string {
  return (e as { response?: { data?: { error?: string } } })?.response?.data?.error ?? String(e);
}

// A device's schedules and calendars: the week, the exceptions, the
// calendars' dates. Read from the controller on request; a change is a
// command (write permission, commands enabled on the gateway) and is read
// back from the controller.
export function BacnetSchedulesDialog({ gatewayId, device, deviceName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [message, setMessage] = useState<string | null>(null);
  const key = ['bacnet-schedules', gatewayId, device];
  const { data: list = [], isLoading } = useQuery({
    queryKey: key,
    queryFn: () => bacnetApi.schedules(gatewayId, device),
    enabled: open,
    refetchInterval: open ? 3000 : false,
  });
  const refresh = useMutation({
    mutationFn: () => bacnetApi.refreshSchedules(gatewayId, device),
    onSuccess: () => setMessage(t('bacnet.schedules.refreshing')),
    onError: (e) => setMessage(errorText(e)),
  });
  const save = useMutation({
    mutationFn: (doc: ScheduleDoc) => bacnetApi.writeSchedule(gatewayId, device, doc),
    onSuccess: () => { setMessage(t('bacnet.schedules.sent')); void qc.invalidateQueries({ queryKey: key }); },
    onError: (e) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-4xl max-h-[88vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <CalendarDays size={18} /> {t('bacnet.schedules.title', { name: deviceName })}
          </DialogTitle>
        </DialogHeader>
        <div className="flex items-center justify-between gap-2 text-sm">
          <span className="text-muted-foreground">{t('bacnet.schedules.hint')}</span>
          <Button size="sm" variant="outline" onClick={() => refresh.mutate()} disabled={refresh.isPending}>
            <RefreshCw size={16} /> {t('bacnet.schedules.read')}
          </Button>
        </div>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        {!isLoading && list.length === 0 && (
          <p className="text-sm text-muted-foreground py-4 text-center">{t('bacnet.schedules.none')}</p>
        )}
        {list.map((s) => (
          <ScheduleCard key={`${s.kind}-${s.instance}`} item={s} saving={save.isPending} onSave={(doc) => save.mutate(doc)} />
        ))}
      </DialogContent>
    </Dialog>
  );
}

function StatusLine({ item }: { item: BacnetSchedule }) {
  const { t } = useTranslation();
  if (item.error) return <span className="text-xs text-destructive">{item.error}</span>;
  if (item.write_status === 'failed') return <span className="text-xs text-destructive">{t('bacnet.schedules.write_failed', { error: item.write_error ?? '' })}</span>;
  if (item.write_status === 'written') return <span className="text-xs text-emerald-600">{t('bacnet.schedules.written', { user: item.written_by ?? '' })}</span>;
  return null;
}

function ScheduleCard({ item, saving, onSave }: { item: BacnetSchedule; saving: boolean; onSave: (doc: ScheduleDoc) => void }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState<ScheduleDoc | null>(null);
  const doc = draft ?? item.doc;
  if (!doc) return <div className="rounded-md border p-3 text-sm">{item.name} <StatusLine item={item} /></div>;
  const edit = (d: ScheduleDoc) => setDraft(d);
  const boolean = doc.value_type === 'boolean';
  const weekly = doc.weekly;

  return (
    <div className="rounded-md border p-3 space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="muted">{t(`bacnet.schedules.kind_${doc.kind}`)} {doc.instance}</Badge>
        <span className="font-medium">{doc.name}</span>
        {doc.kind === 'schedule' && (
          <span className="text-xs text-muted-foreground">
            {t('bacnet.schedules.now', { value: String(doc.present_value ?? '—'), def: String(doc.default ?? '—') })}
          </span>
        )}
        <span className="flex-1" />
        <StatusLine item={item} />
        {draft && (
          <>
            <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
            <Button size="sm" disabled={saving} onClick={() => { onSave(draft); setDraft(null); }}>
              <Save size={16} /> {t('bacnet.schedules.save')}
            </Button>
          </>
        )}
      </div>

      {doc.kind === 'schedule' && weekly && (
        <div className="grid gap-1">
          {DAYS.map((day, i) => (
            <div key={day} className="flex flex-wrap items-center gap-1 text-xs">
              <span className="w-20 shrink-0 font-medium">{t(`bacnet.schedules.day_${day}`)}</span>
              <TimeValues values={weekly[i] ?? []} boolean={boolean}
                onChange={(v) => { const w = weekly.map((x) => [...x]); w[i] = v; edit({ ...doc, weekly: w }); }} />
            </div>
          ))}
        </div>
      )}

      {doc.kind === 'schedule' && (
        <div className="space-y-1">
          <div className="text-xs font-medium">{t('bacnet.schedules.exceptions')}</div>
          {(doc.exceptions ?? []).map((ex, i) => (
            <div key={i} className="flex flex-wrap items-center gap-1 text-xs rounded bg-muted/40 p-1">
              <span className="w-44 shrink-0">{exceptionLabel(ex, t)}</span>
              <span className="text-muted-foreground">P{ex.priority}</span>
              <TimeValues values={ex.values} boolean={boolean}
                onChange={(v) => { const e = [...(doc.exceptions ?? [])]; e[i] = { ...ex, values: v }; edit({ ...doc, exceptions: e }); }} />
              <button type="button" className="ml-auto p-1 text-muted-foreground hover:text-destructive" aria-label={t('common.delete')}
                onClick={() => edit({ ...doc, exceptions: (doc.exceptions ?? []).filter((_, j) => j !== i) })}>
                <X size={16} />
              </button>
            </div>
          ))}
          <AddDate label={t('bacnet.schedules.add_exception')}
            onAdd={(date) => edit({ ...doc, exceptions: [...(doc.exceptions ?? []), { date, values: [], priority: 16 }] })} />
        </div>
      )}

      {doc.kind === 'calendar' && (
        <div className="flex flex-wrap items-center gap-1 text-xs">
          {(doc.dates ?? []).map((d, i) => (
            <span key={i} className="inline-flex items-center gap-1 rounded bg-muted px-2 py-0.5">
              {d.date ?? (d.from ? `${d.from} → ${d.to}` : t('bacnet.schedules.pattern'))}
              <button type="button" aria-label={t('common.delete')} onClick={() => edit({ ...doc, dates: (doc.dates ?? []).filter((_, j) => j !== i) })}>
                <X size={10} />
              </button>
            </span>
          ))}
          <AddDate label={t('bacnet.schedules.add_date')} onAdd={(date) => edit({ ...doc, dates: [...(doc.dates ?? []), { date }] })} />
        </div>
      )}
    </div>
  );
}

function exceptionLabel(ex: ScheduleException, t: TFunction): string {
  if (ex.calendar != null) return t('bacnet.schedules.calendar_ref', { n: ex.calendar });
  if (ex.date) return ex.date;
  if (ex.from) return `${ex.from} → ${ex.to}`;
  return t('bacnet.schedules.pattern');
}

// A day's (or an exception's) time/value pairs, kept in time order.
function TimeValues({ values, boolean, onChange }: { values: ScheduleTimeValue[]; boolean: boolean; onChange: (v: ScheduleTimeValue[]) => void }) {
  const { t } = useTranslation();
  const [time, setTime] = useState('');
  const [value, setValue] = useState('');
  const add = () => {
    if (!/^\d{2}:\d{2}$/.test(time)) return;
    const v: number | boolean | null = value.trim() === '' ? null : boolean ? value === 'true' || value === '1' : Number(value);
    if (typeof v === 'number' && !Number.isFinite(v)) return;
    const next = [...values.filter((x) => x.time !== time), { time, value: v }].sort((a, b) => a.time.localeCompare(b.time));
    onChange(next);
    setTime(''); setValue('');
  };
  return (
    <>
      {values.length === 0 && <span className="text-muted-foreground">—</span>}
      {values.map((tv) => (
        <span key={tv.time} className="inline-flex items-center gap-1 rounded bg-muted px-2 py-0.5 font-mono">
          {tv.time} → {tv.value === null ? t('bacnet.schedules.release') : String(tv.value)}
          <button type="button" aria-label={t('common.delete')} onClick={() => onChange(values.filter((x) => x.time !== tv.time))}><X size={10} /></button>
        </span>
      ))}
      <Input className="h-6 w-20 text-xs" type="time" value={time} onChange={(e) => setTime(e.target.value)} />
      <Input className="h-6 w-20 text-xs" placeholder={t('bacnet.schedules.value_ph')} value={value} onChange={(e) => setValue(e.target.value)}
        onKeyDown={(e) => { if (e.key === 'Enter') add(); }} />
      <button type="button" className="p-1 text-muted-foreground hover:text-foreground" aria-label={t('bacnet.schedules.add')} onClick={add}><Plus size={16} /></button>
    </>
  );
}

function AddDate({ label, onAdd }: { label: string; onAdd: (date: string) => void }) {
  const [date, setDate] = useState('');
  return (
    <span className="inline-flex items-center gap-1 text-xs">
      <Input className="h-6 w-36 text-xs" type="date" value={date} onChange={(e) => setDate(e.target.value)} />
      <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={!date} onClick={() => { onAdd(date); setDate(''); }}>
        <Plus size={16} /> {label}
      </Button>
    </span>
  );
}
