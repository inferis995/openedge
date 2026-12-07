import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ArrowLeft, Check, Thermometer } from 'lucide-react';

import { haccpApi, type PointStatus } from '@/api/compliance';
import { showApiError } from '@/lib/api-error-handler';
import { fmtTime } from '@/lib/mesFormat';
import { limitsText, parseReading, withinLimits } from '@/lib/haccp';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

/**
 * Manual readings, made for a phone (the installed app): the points read by
 * hand (or due for a check), one big field each, the limit beside it, and
 * an immediate answer when the value is out of the limits.
 */
const HaccpReadingPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['haccp-status'], queryFn: haccpApi.status, refetchInterval: 30_000 });
    const [picked, setPicked] = useState<PointStatus | null>(null);
    const [value, setValue] = useState('');
    const [note, setNote] = useState('');
    const [done, setDone] = useState<{ name: string; within: boolean } | null>(null);
    const save = useMutation({
        mutationFn: () => haccpApi.reading(picked!.ccp.id, parseReading(value)!, note),
        onSuccess: (r) => {
            setDone({ name: picked!.ccp.name, within: r.record.within });
            setPicked(null);
            setValue('');
            setNote('');
            qc.invalidateQueries({ queryKey: ['haccp-status'] });
        },
        onError: (e) => showApiError(e, t('haccp.reading.failed')),
    });
    const points = (data?.points ?? []).filter((p) => p.ccp.enabled)
        .sort((a, b) => Number(!!a.ccp.tag_id) - Number(!!b.ccp.tag_id) || Number(b.due) - Number(a.due));
    const v = parseReading(value);

    return (
        <div className="mx-auto max-w-md space-y-4">
            <div className="flex items-center gap-2">
                <Button asChild variant="ghost" size="icon"><Link to="/haccp" aria-label={t('haccp.title')}><ArrowLeft size={18} /></Link></Button>
                <h2 className="flex items-center gap-2 text-xl font-semibold"><Thermometer size={20} /> {t('haccp.reading.title')}</h2>
            </div>
            {done && (
                <div className={cn('flex items-center gap-2 rounded-lg p-3 text-sm', done.within ? 'bg-green-500/10 text-green-700' : 'bg-red-500/10 text-red-700')}>
                    {done.within ? <Check size={16} /> : <AlertTriangle size={16} />}
                    {done.within ? t('haccp.reading.ok', { name: done.name }) : t('haccp.reading.out', { name: done.name })}
                </div>
            )}
            {!picked ? (
                <div className="space-y-2">
                    {points.length === 0 && <p className="text-sm text-muted-foreground">{t('haccp.empty')}</p>}
                    {points.map((p) => (
                        <button key={p.ccp.id} type="button" onClick={() => { setDone(null); setPicked(p); }}
                            className={cn('flex w-full items-center justify-between rounded-lg border p-4 text-left', p.due && 'border-amber-500')}>
                            <span>
                                <span className="block font-medium">{p.ccp.name}</span>
                                <span className="block text-xs text-muted-foreground">{limitsText(p.ccp)} · {p.last_record ? fmtTime(p.last_record.at) : t('haccp.no_record')}</span>
                            </span>
                            {p.due && <span className="text-xs font-semibold text-amber-600">{t('haccp.due')}</span>}
                        </button>
                    ))}
                </div>
            ) : (
                <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (v !== null) save.mutate(); }}>
                    <div className="rounded-lg border p-3">
                        <div className="font-medium">{picked.ccp.name}</div>
                        <div className="text-sm text-muted-foreground">{t('haccp.limits')} {limitsText(picked.ccp)}</div>
                    </div>
                    <Input autoFocus inputMode="decimal" className="h-16 text-center text-3xl" placeholder={picked.ccp.unit}
                        value={value} onChange={(e) => setValue(e.target.value)} aria-label={t('haccp.value')} />
                    {v !== null && !withinLimits(picked.ccp, v) && (
                        <p className="flex items-center gap-2 text-sm text-red-600"><AlertTriangle size={14} /> {t('haccp.reading.will_deviate')}</p>
                    )}
                    <Input placeholder={t('haccp.reading.note')} value={note} onChange={(e) => setNote(e.target.value)} />
                    <div className="flex gap-2">
                        <Button type="button" variant="outline" className="flex-1" onClick={() => setPicked(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" className="flex-1" disabled={v === null || save.isPending}>{t('haccp.reading.save')}</Button>
                    </div>
                </form>
            )}
        </div>
    );
};

export default HaccpReadingPage;
