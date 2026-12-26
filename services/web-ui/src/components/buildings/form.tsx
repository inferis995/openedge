// Shared pieces of the forms of the buildings pages.
import type { ReactNode } from 'react';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

/** A choice among a few, with its name for who does not see the label above it. */
export function Choice({ id, value, onChange, items, disabled, label }: {
    id?: string; value: string; onChange: (v: string) => void; items: { value: string; label: string }[]; disabled?: boolean; label: string;
}) {
    return (
        <Select value={value} onValueChange={onChange} disabled={disabled}>
            <SelectTrigger id={id} aria-label={label}><SelectValue /></SelectTrigger>
            <SelectContent>{items.map((x) => <SelectItem key={x.value} value={x.value}>{x.label}</SelectItem>)}</SelectContent>
        </Select>
    );
}

/** A group of fields of a form, with its name. */
export function Group({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
    return (
        <section className="grid gap-x-4 gap-y-3 border-t pt-4 first:border-t-0 first:pt-0 sm:grid-cols-2">
            <div className="sm:col-span-2">
                <h3 className="font-semibold">{title}</h3>
                {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
            </div>
            {children}
        </section>
    );
}
