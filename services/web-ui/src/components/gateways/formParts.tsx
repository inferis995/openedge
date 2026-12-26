import { useId, useState, type ComponentPropsWithoutRef, type ReactNode } from 'react';
import { ChevronDown } from '@/components/icons';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';

// The pieces the gateway form and the new-plant wizard are built with: one
// grid, one switch row, one fold, so every driver's fields read the same.

/** A named group of fields, divided from the one above by a line. */
export function FormSection({ title, children, className }: { title: ReactNode; children: ReactNode; className?: string }) {
    return (
        <section className={cn('space-y-3 border-t pt-4 first:border-t-0 first:pt-0', className)}>
            <h3 className="text-sm font-semibold">{title}</h3>
            {children}
        </section>
    );
}

/** Four columns: an address takes two, a port or an id takes one. */
export function FieldGrid({ children, className }: { children: ReactNode; className?: string }) {
    return <div className={cn('grid grid-cols-2 gap-4 sm:grid-cols-4', className)}>{children}</div>;
}

/** Switches one under the other, divided by lines; what follows brings its own line. */
export function ToggleList({ children }: { children: ReactNode }) {
    return <div className="mb-0! divide-y border-t">{children}</div>;
}

export function ToggleRow({ label, hint, checked, onChange, children }: {
    label: ReactNode;
    hint?: ReactNode;
    checked: boolean;
    onChange: (v: boolean) => void;
    /** The fields that count only when it is on. */
    children?: ReactNode;
}) {
    const id = useId();
    return (
        <div className="py-3">
            <div className="flex items-start justify-between gap-6">
                <div className="min-w-0">
                    <Label htmlFor={id}>{label}</Label>
                    {hint && <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>}
                </div>
                <Switch id={id} checked={checked} onCheckedChange={onChange} className="mt-0.5" />
            </div>
            {children && <div className="mt-3 space-y-3">{children}</div>}
        </div>
    );
}

/** The rarely used parameters, closed until someone needs them (or has set one). */
export function Fold({ title, summary, defaultOpen = false, keepOpen = false, children }: {
    title: ReactNode;
    /** What is inside, while it is closed. */
    summary?: ReactNode;
    defaultOpen?: boolean;
    /** Something inside is to be put right. */
    keepOpen?: boolean;
    children: ReactNode;
}) {
    const [opened, setOpen] = useState(defaultOpen);
    const open = opened || keepOpen;
    return (
        <Collapsible open={open} onOpenChange={setOpen} className="border-t">
            <CollapsibleTrigger className="flex w-full items-center justify-between gap-4 py-3 text-left hover:text-primary max-sm:min-h-12">
                <span className="min-w-0">
                    <span className="block text-sm font-semibold">{title}</span>
                    {!open && summary && <span className="block truncate text-xs text-muted-foreground">{summary}</span>}
                </span>
                <ChevronDown size={16} className={cn('shrink-0 text-muted-foreground transition-transform', open && 'rotate-180')} aria-hidden />
            </CollapsibleTrigger>
            <CollapsibleContent className="space-y-4 pb-4 has-[>:last-child.divide-y]:pb-0">{children}</CollapsibleContent>
        </Collapsible>
    );
}

/** A number with its unit inside the field. An empty field is empty, not NaN. */
export function NumberInput({ value, unit, className, ...props }: Omit<ComponentPropsWithoutRef<'input'>, 'type' | 'value'> & {
    value: number | string | undefined;
    unit?: string;
}) {
    const shown = value === undefined || Number.isNaN(value) ? '' : value;
    const input = <Input type="number" inputMode="numeric" value={shown} className={cn(unit && 'pr-10', className)} {...props} />;
    if (!unit) return input;
    return (
        <div className="relative">
            {input}
            <span aria-hidden className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-muted-foreground">{unit}</span>
        </div>
    );
}
