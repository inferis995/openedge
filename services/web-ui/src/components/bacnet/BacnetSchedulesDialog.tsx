import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { bacnetApi, type BacnetSchedule, type ScheduleDateEntry, type ScheduleDoc, type ScheduleException, type ScheduleTimeValue } from '@/api/bacnet';
import { DiscoveryDialog, ScanPanel, SourceList, SourceRow } from '@/components/gateways/discovery';
import { useNotice } from '@/components/gateways/discoveryState';
import { CalendarDays, Plus, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';

interface Props {
  gatewayId: number;
  device: number;
  deviceName: string;
  open: boolean;
  onClose: () => void;
}

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const;
const HOURS = [0, 6, 12, 18, 24];

// A device's schedules and calendars: the week, the exceptions, the
// calendars' dates. Read from the controller on request; a change is a
// command (write permission, commands enabled on the gateway) and is read
// back from the controller.
export function BacnetSchedulesDialog({ gatewayId, device, deviceName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const state = useNotice();
  const key = ['bacnet-schedules', gatewayId, device];
  const query = useQuery({
    queryKey: key,
    queryFn: () => bacnetApi.schedules(gatewayId, device),
    enabled: open,
    refetchInterval: open ? 3000 : false,
  });
  const list = query.data ?? [];
  const refresh = useMutation({
    mutationFn: () => bacnetApi.refreshSchedules(gatewayId, device),
    onSuccess: () => state.say(t('bacnet.schedules.refreshing')),
    onError: state.fail,
  });
  const save = useMutation({
    mutationFn: (doc: ScheduleDoc) => bacnetApi.writeSchedule(gatewayId, device, doc),
    onSuccess: () => { state.say(t('bacnet.schedules.sent')); void qc.invalidateQueries({ queryKey: key }); },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('bacnet.schedules.title')} gatewayName={deviceName} open={open} onClose={onClose} state={state}>
      <ScanPanel query={query} refreshable={false} count={list.length} icon={CalendarDays}
        action={{ label: t('bacnet.schedules.read'), run: () => refresh.mutate(), pending: refresh.isPending }}
        text={{ summary: t('bacnet.schedules.count', { count: list.length }), note: t('bacnet.schedules.hint'), never: t('bacnet.schedules.none'), hint: t('bacnet.schedules.none_hint') }}>
        <SourceList items={list} idOf={(s) => `${s.kind}-${s.instance}`} textOf={(s) => s.name} search={t('bacnet.schedules.search')} initiallyOpen>
          {(s, row) => <ScheduleRow item={s} {...row} saving={save.isPending} onSave={(doc) => save.mutate(doc)} />}
        </SourceList>
      </ScanPanel>
    </DiscoveryDialog>
  );
}

function ScheduleRow({ item, open, onToggle, saving, onSave }: {
  item: BacnetSchedule; open: boolean; onToggle: () => void; saving: boolean; onSave: (doc: ScheduleDoc) => void;
}) {
  const { t, i18n } = useTranslation();
  const [draft, setDraft] = useState<ScheduleDoc | null>(null);
  const doc = draft ?? item.doc;
  const show = (v: unknown) => valueText(v, t, i18n.language);
  const failed = item.write_status === 'failed';
  const head = {
    name: doc?.name || item.name,
    detail: `${t(`bacnet.schedules.kind_${item.kind}`)} ${item.instance}`,
    error: item.error || (failed ? t('bacnet.schedules.write_failed', { error: item.write_error ?? '' }) : null),
    state: !item.error && item.write_status === 'written' && (
      <StatusBadge tone="good">{t('bacnet.schedules.written', { user: item.written_by ?? '' })}</StatusBadge>
    ),
    open, onToggle,
  };
  if (!doc) return <SourceRow {...head}><p className="py-3 pl-11 pr-4 text-sm text-muted-foreground">{t('bacnet.schedules.unread')}</p></SourceRow>;

  const boolean = doc.value_type === 'boolean';
  const weekly = doc.weekly;
  const exceptions = doc.exceptions ?? [];
  return (
    <SourceRow {...head}
      count={doc.kind === 'schedule' && t('bacnet.schedules.now', { value: show(doc.present_value), def: show(doc.default) })}>
      <div className="space-y-5 px-4 py-4 sm:pl-11">
        {doc.kind === 'schedule' && weekly && (
          <div>
            <DayGrid className="max-sm:hidden" track={(
              <div className="relative h-5 text-xs text-muted-foreground" aria-hidden>
                {HOURS.map((h) => (
                  <span key={h} className="absolute" style={{ left: `${(h / 24) * 100}%`, transform: `translateX(-${(h / 24) * 100}%)` }}>{h}</span>
                ))}
              </div>
            )} />
            <div className="divide-y border-y">
              {DAYS.map((day, i) => (
                <TimeValues key={day} label={t(`bacnet.schedules.day_${day}`)} values={weekly[i] ?? []} boolean={boolean}
                  onChange={(v) => { const w = weekly.map((x) => [...x]); w[i] = v; setDraft({ ...doc, weekly: w }); }} />
              ))}
            </div>
          </div>
        )}
        {doc.kind === 'schedule' && (
          <section className="space-y-2">
            <h3 className="text-sm font-semibold">{t('bacnet.schedules.exceptions')}</h3>
            {exceptions.length > 0 && (
              <div className="divide-y border-y">
                {exceptions.map((ex, i) => {
                  const label = exceptionLabel(ex, t, i18n.language);
                  return (
                    <TimeValues key={i} values={ex.values} boolean={boolean}
                      label={<>{label}<span className="block text-xs font-normal text-muted-foreground">{t('bacnet.schedules.priority', { n: ex.priority })}</span></>}
                      onRemove={() => setDraft({ ...doc, exceptions: exceptions.filter((_, j) => j !== i) })}
                      removeLabel={t('bacnet.schedules.remove', { what: label })}
                      onChange={(v) => { const e = [...exceptions]; e[i] = { ...ex, values: v }; setDraft({ ...doc, exceptions: e }); }} />
                  );
                })}
              </div>
            )}
            <AddDate label={t('bacnet.schedules.add_exception')}
              onAdd={(date) => setDraft({ ...doc, exceptions: [...exceptions, { date, values: [], priority: 16 }] })} />
          </section>
        )}
        {doc.kind === 'calendar' && (
          <div className="space-y-3">
            <ul className="flex flex-wrap gap-2">
              {(doc.dates ?? []).map((d, i) => {
                const label = dateLabel(d, t, i18n.language);
                return <Chip key={i} remove={t('bacnet.schedules.remove', { what: label })} onRemove={() => setDraft({ ...doc, dates: (doc.dates ?? []).filter((_, j) => j !== i) })}>{label}</Chip>;
              })}
            </ul>
            <AddDate label={t('bacnet.schedules.add_date')} onAdd={(date) => setDraft({ ...doc, dates: [...(doc.dates ?? []), { date }] })} />
          </div>
        )}
      </div>
      {draft && (
        <div className="sticky -bottom-5 z-10 flex flex-wrap items-center justify-between gap-3 border-t bg-card px-4 py-3 max-sm:-bottom-4 sm:pl-11">
          <span className="text-sm font-medium">{t('bacnet.schedules.unsaved')}</span>
          <div className="flex gap-2 max-sm:w-full max-sm:[&>*]:flex-1">
            <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
            <Button size="sm" disabled={saving} onClick={() => { onSave(draft); setDraft(null); }}>{t('bacnet.schedules.save')}</Button>
          </div>
        </div>
      )}
    </SourceRow>
  );
}

const day = (iso: string, lang: string) => {
  const d = new Date(`${iso}T00:00:00`);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString(lang, { day: 'numeric', month: 'short', year: 'numeric' });
};

function dateLabel(d: ScheduleDateEntry, t: TFunction, lang: string): string {
  if (d.date) return day(d.date, lang);
  if (d.from) return t('bacnet.schedules.span', { from: day(d.from, lang), to: d.to ? day(d.to, lang) : '–' });
  return t('bacnet.schedules.pattern');
}

function exceptionLabel(ex: ScheduleException, t: TFunction, lang: string): string {
  return ex.calendar != null ? t('bacnet.schedules.calendar_ref', { n: ex.calendar }) : dateLabel(ex, t, lang);
}

// Null hands the point back to the schedule's default.
function valueText(v: unknown, t: TFunction, lang: string): string {
  if (v === undefined || v === null) return t('bacnet.schedules.release');
  if (typeof v === 'boolean') return t(v ? 'bacnet.schedules.on' : 'bacnet.schedules.off');
  return typeof v === 'number' ? v.toLocaleString(lang, { maximumFractionDigits: 3 }) : String(v);
}

function DayGrid({ label, track, edit, className }: { label?: ReactNode; track: ReactNode; edit?: ReactNode; className?: string }) {
  return (
    <div className={`grid items-start gap-x-4 gap-y-2 sm:grid-cols-[9rem_minmax(0,1fr)_18rem] ${className ?? ''}`}>
      <div className="text-sm font-medium sm:py-1.5">{label}</div>
      <div className="min-w-0">{track}</div>
      <div>{edit}</div>
    </div>
  );
}

function Chip({ children, remove, onRemove }: { children: ReactNode; remove: string; onRemove: () => void }) {
  return (
    <li className="inline-flex h-8 items-center rounded-md border bg-card pl-2.5 text-sm max-sm:h-10">
      {children}
      <button type="button" aria-label={remove} title={remove} onClick={onRemove}
        className="grid h-full w-8 place-items-center text-muted-foreground hover:text-foreground max-sm:w-10">
        <X size={16} aria-hidden />
      </button>
    </li>
  );
}

const minutes = (time: string) => Number(time.slice(0, 2)) * 60 + Number(time.slice(3, 5));

// A day (or an exception): what runs when, drawn over the 24 hours, and its
// time/value pairs, kept in time order.
function TimeValues({ label, values, boolean, onChange, onRemove, removeLabel }: {
  label: ReactNode; values: ScheduleTimeValue[]; boolean: boolean; onChange: (v: ScheduleTimeValue[]) => void; onRemove?: () => void; removeLabel?: string;
}) {
  const { t, i18n } = useTranslation();
  const [time, setTime] = useState('');
  const [value, setValue] = useState('');
  const show = (v: ScheduleTimeValue['value']) => valueText(v, t, i18n.language);
  const add = () => {
    if (!/^\d{2}:\d{2}$/.test(time)) return;
    const v: number | boolean | null = value.trim() === '' ? null : boolean ? value === 'true' || value === '1' : Number(value);
    if (typeof v === 'number' && !Number.isFinite(v)) return;
    onChange([...values.filter((x) => x.time !== time), { time, value: v }].sort((a, b) => a.time.localeCompare(b.time)));
    setTime(''); setValue('');
  };
  const spans = values.map((tv, i) => ({ ...tv, from: minutes(tv.time), to: i + 1 < values.length ? minutes(values[i + 1].time) : 1440 }))
    .filter((s) => s.value !== null && s.value !== false && s.to > s.from);
  return (
    <DayGrid className="py-2.5"
      label={onRemove ? (
        <div className="flex items-start justify-between gap-1">
          <span>{label}</span>
          <IconButton size="sm" icon={X} label={removeLabel ?? t('common.delete')} onClick={onRemove} className="-my-1" />
        </div>
      ) : label}
      track={(
        <div className="space-y-2">
          <div className="relative h-8 overflow-hidden rounded-sm bg-muted" aria-hidden>
            {spans.map((s) => (
              <span key={s.time} className="absolute inset-y-0 flex items-center overflow-hidden border-l-2 border-primary bg-primary/20 px-1.5 text-xs font-medium"
                style={{ left: `${(s.from / 1440) * 100}%`, width: `${((s.to - s.from) / 1440) * 100}%` }}>
                {s.to - s.from >= 120 && show(s.value)}
              </span>
            ))}
            {[6, 12, 18].map((h) => <span key={h} className="absolute inset-y-0 w-px bg-border" style={{ left: `${(h / 24) * 100}%` }} />)}
          </div>
          {values.length > 0 && (
            <ul className="flex flex-wrap gap-1.5">
              {values.map((tv) => (
                <Chip key={tv.time} remove={t('bacnet.schedules.remove', { what: tv.time })} onRemove={() => onChange(values.filter((x) => x.time !== tv.time))}>
                  <span className="text-muted-foreground">{tv.time}</span><span className="ml-2 font-medium">{show(tv.value)}</span>
                </Chip>
              ))}
            </ul>
          )}
        </div>
      )}
      edit={(
        <div className="flex items-center gap-2">
          <Input className="w-32 shrink-0 max-sm:w-36" type="time" value={time} onChange={(e) => setTime(e.target.value)} aria-label={t('bacnet.schedules.time')} />
          {boolean ? (
            <NativeSelect className="min-w-0 flex-1" value={value} onChange={(e) => setValue(e.target.value)} aria-label={t('bacnet.schedules.value_ph')}>
              <option value="">{t('bacnet.schedules.release')}</option>
              <option value="true">{t('bacnet.schedules.on')}</option>
              <option value="false">{t('bacnet.schedules.off')}</option>
            </NativeSelect>
          ) : (
            <Input className="min-w-0 flex-1" placeholder={t('bacnet.schedules.value_ph')} value={value} onChange={(e) => setValue(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') add(); }} />
          )}
          <IconButton icon={Plus} variant="outline" label={t('bacnet.schedules.add')} onClick={add} disabled={!time} />
        </div>
      )} />
  );
}

function AddDate({ label, onAdd }: { label: string; onAdd: (date: string) => void }) {
  const [date, setDate] = useState('');
  return (
    <div className="flex items-center gap-2">
      <Input className="w-40 max-sm:w-44" type="date" value={date} onChange={(e) => setDate(e.target.value)} aria-label={label} />
      <Button variant="outline" disabled={!date} onClick={() => { onAdd(date); setDate(''); }}>{label}</Button>
    </div>
  );
}
