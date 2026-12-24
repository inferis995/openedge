// Shared pieces of the interlocks and sequences pages (docs/modules/SEQUENCES.md).
import { useTranslation } from 'react-i18next';
import { ShieldAlert, Trash2 } from '@/components/icons';

import type { StepWrite } from '@/api/sequences';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { TagSelect } from '@/components/mes/common';

/** The banner every page of the module carries: this is not a safety system. */
export function NotSafetyBanner() {
    const { t } = useTranslation();
    return (
        <div className="flex items-start gap-2 rounded-md border border-status-warning/30 bg-status-warning/10 p-3 text-sm text-status-warning">
            <ShieldAlert size={16} className="mt-0.5 shrink-0" />
            <span>{t('sequences.not_safety')}</span>
        </div>
    );
}

/** A list of tag writes (tag, value), editable. */
export function WritesEditor({ value, onChange, addLabel }: { value: StepWrite[]; onChange: (v: StepWrite[]) => void; addLabel: string }) {
    const { t } = useTranslation();
    const set = (i: number, patch: Partial<StepWrite>) => onChange(value.map((w, j) => (j === i ? { ...w, ...patch } : w)));
    return (
        <div className="grid gap-2">
            {value.map((w, i) => (
                <div key={i} className="flex items-center gap-2">
                    <div className="min-w-0 flex-1">
                        <TagSelect value={w.tag_id || ''} onChange={(v) => set(i, { tag_id: v === '' ? 0 : v })} />
                    </div>
                    <Input className="w-24" type="number" value={w.value} aria-label={t('sequences.common.value')}
                        onChange={(e) => set(i, { value: Number(e.target.value) })} />
                    <Button type="button" variant="ghost" size="icon" aria-label={t('sequences.common.remove')}
                        onClick={() => onChange(value.filter((_, j) => j !== i))}>
                        <Trash2 size={16} />
                    </Button>
                </div>
            ))}
            <div>
                <Button type="button" variant="outline" size="sm" onClick={() => onChange([...value, { tag_id: 0, value: 1 }])}>{addLabel}</Button>
            </div>
        </div>
    );
}
