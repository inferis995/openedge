import { useId, useState, type ReactNode } from 'react';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { numberOrNull, numberText, readNumber } from '@/lib/numbers';
import { cn } from '@/lib/utils';

// The fields of the properties panel: compact for the mouse, a finger tall on
// a phone, and each with its name tied to it.

const CONTROL = 'h-8';

/** A group of properties: a heading, then its fields. */
export function PropertySection({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
    return (
        <section className="space-y-3 border-t px-4 py-4">
            <div className="flex min-h-6 items-center justify-between gap-2">
                <h3 className="text-sm font-semibold">{title}</h3>
                {action}
            </div>
            {children}
        </section>
    );
}

/** Two short fields side by side. */
export function Pair({ children }: { children: ReactNode }) {
    return <div className="grid grid-cols-2 items-end gap-3">{children}</div>;
}

export function PropertyField({ label, htmlFor, hint, children }: { label: string; htmlFor?: string; hint?: string; children: ReactNode }) {
    return (
        <div className="grid content-start gap-1">
            <Label htmlFor={htmlFor} className="text-xs font-normal text-muted-foreground">{label}</Label>
            {children}
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

export function TextField({ label, value, onChange, placeholder, hint }: {
    label: string; value: string; onChange: (value: string) => void; placeholder?: string; hint?: string;
}) {
    const id = useId();
    return (
        <PropertyField label={label} htmlFor={id} hint={hint}>
            <Input id={id} className={CONTROL} value={value} placeholder={placeholder} onChange={(e) => onChange(e.target.value)} />
        </PropertyField>
    );
}

/**
 * A number. While it is being typed the field shows what was typed: written
 * straight into the drawing, an empty field became its default under the
 * cursor and 1280 could not be typed over 600. What is not a number is never
 * passed on; an empty field is `undefined` where that means something.
 */
export function NumberField({ label, value, onChange, optional, onLeave, min, max, step, placeholder }: {
    label: string;
    value: number | null | undefined;
    onChange: (value: number | undefined) => void;
    /** An empty field is an answer: no limit, no threshold. */
    optional?: boolean;
    /** Passes the number on when the field is left, not at every digit. */
    onLeave?: boolean;
    min?: number; max?: number; step?: number | 'any'; placeholder?: string;
}) {
    const id = useId();
    const [draft, setDraft] = useState<string | null>(null);
    const pass = (raw: string) => {
        if (!raw.trim()) { if (optional) onChange(undefined); return; }
        const n = numberOrNull(raw);
        if (n !== null) onChange(n);
    };
    const leave = () => {
        if (onLeave && draft !== null) pass(draft);
        setDraft(null);
    };
    const typed = draft === null ? value : readNumber(draft);
    const wrong = typed != null && !(typed >= (min ?? -Infinity) && typed <= (max ?? Infinity));
    // The arrow keys move the number, as they do in a number field of the browser.
    const move = (by: number) => {
        const to = Number((((Number.isNaN(typed) ? value : typed) ?? 0) + by * (typeof step === 'number' ? step : 1)).toPrecision(12));
        const text = numberText(Math.min(max ?? to, Math.max(min ?? to, to)));
        setDraft(text);
        if (!onLeave) pass(text);
    };
    return (
        <PropertyField label={label} htmlFor={id}>
            <Input id={id} inputMode="decimal" autoComplete="off" className={cn(CONTROL, 'tabular-nums')} placeholder={placeholder}
                value={draft ?? (value == null ? '' : numberText(value))} aria-invalid={wrong || undefined}
                onChange={(e) => { setDraft(e.target.value); if (!onLeave) pass(e.target.value); }}
                onKeyDown={(e) => {
                    if (e.key === 'Enter') leave();
                    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') { e.preventDefault(); move(e.key === 'ArrowUp' ? 1 : -1); }
                }}
                onBlur={leave} />
        </PropertyField>
    );
}

/** Numbers separated by commas. An empty field is `undefined`: the symbol's own default. */
export function NumberListField({ label, value, placeholder, onChange }: {
    label: string; value: number[] | undefined; placeholder?: string; onChange: (values: number[] | undefined) => void;
}) {
    const id = useId();
    // The text as typed: a comma just typed is not a value yet.
    const [draft, setDraft] = useState<string | null>(null);
    return (
        <PropertyField label={label} htmlFor={id}>
            <Input id={id} className={cn(CONTROL, 'tabular-nums')} placeholder={placeholder}
                value={draft ?? (Array.isArray(value) ? value.join(', ') : '')}
                onChange={(e) => {
                    setDraft(e.target.value);
                    const values = e.target.value.split(/[\s,;]+/).filter(Boolean).map(Number).filter(Number.isFinite);
                    onChange(values.length ? values : undefined);
                }}
                onBlur={() => setDraft(null)} />
        </PropertyField>
    );
}

export function ChoiceField({ label, value, onChange, options }: {
    label: string; value: string; onChange: (value: string) => void; options: { value: string; label: string }[];
}) {
    const id = useId();
    return (
        <PropertyField label={label} htmlFor={id}>
            <NativeSelect id={id} className={cn(CONTROL, 'w-full')} value={value} onChange={(e) => onChange(e.target.value)}>
                {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
            </NativeSelect>
        </PropertyField>
    );
}

export function CheckField({ label, checked, onChange }: { label: string; checked: boolean; onChange: (checked: boolean) => void }) {
    return (
        <label className="flex min-h-7 cursor-pointer items-center gap-2 text-sm max-sm:min-h-11">
            <Checkbox checked={checked} onCheckedChange={onChange} />
            {label}
        </label>
    );
}

/** A colour, picked or typed: #rrggbb, passed on once it is whole. */
export function ColorField({ label, value, onChange }: { label: string; value: string; onChange: (value: string) => void }) {
    const id = useId();
    const [draft, setDraft] = useState<string | null>(null);
    return (
        <PropertyField label={label} htmlFor={id}>
            <div className="flex h-8 items-stretch overflow-hidden rounded-md border border-input bg-card focus-within:border-ring focus-within:ring-1 focus-within:ring-ring max-sm:h-11">
                <Swatch value={value} onChange={onChange} label={label} className="w-9 border-r border-input" />
                <input id={id} value={draft ?? value} spellCheck={false} maxLength={7}
                    className="min-w-0 flex-1 bg-transparent px-2 font-mono text-xs focus:outline-hidden max-sm:text-base"
                    onChange={(e) => {
                        setDraft(e.target.value);
                        if (/^#[0-9a-f]{6}$/i.test(e.target.value)) onChange(e.target.value);
                    }}
                    onBlur={() => setDraft(null)} />
            </div>
        </PropertyField>
    );
}

/** The square that opens the browser's colour picker. */
export function Swatch({ value, onChange, label, className }: { value: string; onChange: (value: string) => void; label: string; className?: string }) {
    return (
        <input type="color" value={value} aria-label={label} title={label} onChange={(e) => onChange(e.target.value)}
            className={cn('h-auto shrink-0 cursor-pointer appearance-none self-stretch bg-transparent p-0 [&::-webkit-color-swatch-wrapper]:h-full [&::-moz-color-swatch]:rounded-none [&::-moz-color-swatch]:border-0 [&::-webkit-color-swatch-wrapper]:p-0 [&::-webkit-color-swatch]:rounded-none [&::-webkit-color-swatch]:border-0', className)} />
    );
}

/** The browser's file field behind one of our buttons. */
export function FileButton({ label, accept, onFile }: { label: string; accept: string; onFile: (file: File) => void }) {
    return (
        <label className="flex h-8 cursor-pointer items-center justify-center rounded-md border border-input bg-card px-3 text-sm font-medium hover:bg-accent focus-within:outline-2 focus-within:outline-ring max-sm:h-11">
            {label}
            <input type="file" accept={accept} className="sr-only" onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = '';
                if (file) onFile(file);
            }} />
        </label>
    );
}
