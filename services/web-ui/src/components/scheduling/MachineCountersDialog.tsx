// The counters of a machine: what an operation counts with when the plan
// puts it there and neither its routing nor its order names some.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import type { MachineCounters } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { TagSelect } from '@/components/mes/common';

export function MachineCountersDialog({ machine, value, saving, onSave, onClose }: {
    machine: string; value: MachineCounters; saving: boolean; onSave: (v: MachineCounters) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const [c, setC] = useState(value);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('sched.res.counters_of', { machine })}</DialogTitle>
                    <DialogDescription>{t('sched.res.counters_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3">
                    {([['good_tag_id', 'mes.orders.good_tag'], ['total_tag_id', 'mes.orders.total_tag'], ['scrap_tag_id', 'mes.orders.scrap_tag']] as const).map(([k, label]) => (
                        <div key={k} className="grid gap-1">
                            <Label htmlFor={`mc-${k}`}>{t(label)}</Label>
                            <TagSelect id={`mc-${k}`} value={c[k] ?? ''} onChange={(v) => setC({ ...c, [k]: v || null })} />
                        </div>
                    ))}
                    <div className="grid gap-1">
                        <Label htmlFor="mc-max">{t('sched.res.counter_max')}</Label>
                        <Input id="mc-max" type="number" min={0} value={c.counter_max || ''} onChange={(e) => setC({ ...c, counter_max: Number(e.target.value) || 0 })} />
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={() => onSave(c)}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
