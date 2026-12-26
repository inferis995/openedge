// The counters of a machine: what an operation counts with when the plan
// moves it there, or when it has none of its own.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import type { MachineCounters } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field, TagSelect } from '@/components/mes/common';

export function MachineCountersDialog({ machine, value, saving, onSave, onClose }: {
    machine: string; value: MachineCounters; saving: boolean; onSave: (v: MachineCounters) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const [c, setC] = useState(value);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('sched.res.counters_of', { machine })}</DialogTitle>
                    <DialogDescription>{t('sched.res.counters_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    {([['good_tag_id', 'mes.orders.good_tag'], ['total_tag_id', 'mes.orders.total_tag'], ['scrap_tag_id', 'mes.orders.scrap_tag']] as const).map(([k, label]) => (
                        <Field key={k} label={t(label)}>
                            <TagSelect id={`mc-${k}`} value={c[k] ?? ''} onChange={(v) => setC({ ...c, [k]: v || null })} />
                        </Field>
                    ))}
                    <Field label={t('mes.orders.counter_max')} hint={t('sched.res.counter_max_hint')}>
                        <Input id="mc-max" type="number" min={0} value={c.counter_max || ''} onChange={(e) => setC({ ...c, counter_max: Number(e.target.value) || 0 })} />
                    </Field>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={() => onSave(c)}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
