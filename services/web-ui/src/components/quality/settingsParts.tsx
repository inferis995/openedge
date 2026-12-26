// The rows and lists of the settings of quality, labor and scheduling.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Trash2 } from '@/components/icons';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';

/** The panel of settings that save together: the groups, then the save bar. */
export function Panel({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
    return (
        <div className="rounded-lg border bg-card">
            <div className="px-4 py-5 sm:px-5">{children}</div>
            {footer && <div className="border-t px-4 py-3 sm:px-5">{footer}</div>}
        </div>
    );
}

/** A group of settings inside a panel, under its heading; a line parts it from the one before. */
export function Group({ title, help, children, className }: { title: ReactNode; help?: ReactNode; children: ReactNode; className?: string }) {
    return (
        <div role="group" className={cn('space-y-3 border-t py-5 first:border-t-0 first:pt-0 last:pb-0', className)}>
            <div className="space-y-0.5">
                <h3 className="text-sm font-semibold">{title}</h3>
                {help && <p className="max-w-[72ch] text-sm text-muted-foreground">{help}</p>}
            </div>
            {children}
        </div>
    );
}

/** What is on or off: what it does on the left, the switch at the end. */
export function SwitchRow({ id, label, hint, checked, onChange, disabled }: {
    id: string; label: ReactNode; hint?: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean;
}) {
    return (
        <div className="flex min-h-11 items-center justify-between gap-6 py-2">
            <div className="min-w-0 space-y-0.5">
                <Label htmlFor={id}>{label}</Label>
                {hint && <p className="max-w-[72ch] text-sm text-muted-foreground">{hint}</p>}
            </div>
            <Switch id={id} checked={checked} onCheckedChange={onChange} disabled={disabled} />
        </div>
    );
}

/** A number with its unit beside it, as wide as what goes in it; out of its bounds it says them. */
export function NumberField({ id, label, hint, unit, value, onChange, min, max, step, disabled }: {
    id: string; label: ReactNode; hint?: ReactNode; unit?: string; value: number; onChange: (v: number) => void;
    min?: number; max?: number; step?: number; disabled?: boolean;
}) {
    const { t } = useTranslation();
    const outside = !disabled && min !== undefined && max !== undefined && (value < min || value > max);
    return (
        <Field label={label} htmlFor={id} hint={hint} error={outside && t('sched.settings.out_of_range', { min, max })}>
            <div className="flex items-center gap-2">
                <Input id={id} type="number" min={min} max={max} step={step} disabled={disabled} className="w-28" value={value}
                    onChange={(e) => onChange(Number(e.target.value))} />
                {unit && <span className="text-sm text-muted-foreground">{unit}</span>}
            </div>
        </Field>
    );
}

/** People with a task in a module: who, for what, and a way to add one below. */
export function PeopleList({ people, empty, onRemove, removeLabel, children }: {
    people: { id: number; name: string; note?: string }[]; empty: string;
    /** Only for whoever may change the list. */
    onRemove?: (id: number, name: string) => void; removeLabel: (name: string) => string; children?: ReactNode;
}) {
    return (
        <div className="divide-y rounded-lg border bg-card">
            {people.length === 0 ? <p className="px-4 py-3 text-sm text-muted-foreground">{empty}</p> : (
                <ul className="divide-y">
                    {people.map((p) => (
                        <li key={p.id} className="flex min-h-12 items-center justify-between gap-3 px-4 py-1.5 text-sm">
                            <span className="min-w-0"><span className="font-medium">{p.name}</span>{p.note && <span className="ml-3 text-muted-foreground">{p.note}</span>}</span>
                            {onRemove && <IconButton icon={Trash2} label={removeLabel(p.name)} onClick={() => onRemove(p.id, p.name)} />}
                        </li>
                    ))}
                </ul>
            )}
            {children && <div className="flex flex-wrap items-center gap-2 px-4 py-3">{children}</div>}
        </div>
    );
}
