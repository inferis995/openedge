// Shared pieces of the interlocks and sequences pages (docs/modules/SEQUENCES.md).
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus, ShieldAlert, Trash2 } from '@/components/icons';

import type { StepWrite } from '@/api/sequences';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { TagSelect } from '@/components/mes/common';
import { SEVERITIES } from '@/lib/sequences';
import { cn } from '@/lib/utils';

/** The notice every page of the module carries: this is not a safety system. */
export function NotSafetyBanner() {
    const { t } = useTranslation();
    return (
        <Alert>
            <ShieldAlert aria-hidden />
            <AlertDescription>{t('sequences.not_safety')}</AlertDescription>
        </Alert>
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
                    <Input className="w-24 text-right" type="number" value={w.value} aria-label={t('sequences.common.value')}
                        onChange={(e) => set(i, { value: Number(e.target.value) })} />
                    <IconButton icon={Trash2} label={t('sequences.common.remove')} className="text-muted-foreground"
                        onClick={() => onChange(value.filter((_, j) => j !== i))} />
                </div>
            ))}
            <AddRow onClick={() => onChange([...value, { tag_id: 0, value: 1 }])}>{addLabel}</AddRow>
        </div>
    );
}

/** "Add one more" at the end of a list inside a form. */
export function AddRow({ onClick, children }: { onClick: () => void; children: ReactNode }) {
    return (
        <div>
            <Button type="button" variant="outline" size="sm" onClick={onClick}><Plus size={16} />{children}</Button>
        </div>
    );
}

/** A part of a long form: its heading, one line on what it does, its fields. */
export function FormSection({ title, hint, children, className }: { title: ReactNode; hint?: ReactNode; children: ReactNode; className?: string }) {
    return (
        <section className={cn('grid gap-3 border-t pt-4 first:border-t-0 first:pt-0', className)}>
            <div>
                <h3 className="text-base font-semibold">{title}</h3>
                {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
            </div>
            {children}
        </section>
    );
}

/** A switch with its sentence next to it: the whole line can be pressed. */
export function SwitchLine({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
    return (
        <label className="flex min-h-6 items-center gap-3 text-sm">
            <Switch checked={checked} onCheckedChange={onChange} />{children}
        </label>
    );
}

export function SeveritySelect({ value, onChange, id }: { value: string; onChange: (v: string) => void; id?: string }) {
    const { t } = useTranslation();
    return (
        <NativeSelect className="w-full" id={id} value={value} onChange={(e) => onChange(e.target.value)}>
            {SEVERITIES.map((s) => <option key={s} value={s}>{t(`sequences.severity.${s}`, { defaultValue: s })}</option>)}
        </NativeSelect>
    );
}

/** Why Save is off: what is still to be filled in, next to the button. */
export function MissingNote({ fields }: { fields: (string | false)[] }) {
    const { t } = useTranslation();
    const list = fields.filter((f): f is string => !!f);
    if (list.length === 0) return null;
    return <p className="text-sm text-muted-foreground sm:mr-auto sm:self-center">{t('sequences.common.missing', { fields: list.join(', ').toLowerCase() })}</p>;
}
