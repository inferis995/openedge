import type { ReactNode } from 'react';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Textarea } from '@/components/ui/textarea';
import { cn } from '@/lib/utils';
import { NumberInput, ToggleRow } from './formParts';

type Config = Record<string, unknown>;

interface FieldOptions {
    placeholder?: string;
    hint?: ReactNode;
    optional?: boolean;
    /** 'wide' takes the whole row, 'half' two columns of four, 'one' a single column. */
    size?: 'wide' | 'half' | 'one';
}

const SIZE = { wide: 'col-span-2 sm:col-span-4', half: 'col-span-2', one: '' };

/**
 * The fields of a driver's connection_config, by key. A cleared number is
 * kept as '' (the driver's own default then applies: see the clean*Config of
 * each driver), never as 0.
 */
export function configFields(prefix: string, value: Config, onChange: (c: Config) => void) {
    const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
    const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
    const id = (k: string) => `${prefix}-${k}`;

    return {
        set,
        str,
        text: (k: string, label: string, { placeholder, hint, optional, size = 'half' }: FieldOptions = {}) => (
            <Field label={label} htmlFor={id(k)} hint={hint} optional={optional} className={SIZE[size]}>
                <Input id={id(k)} value={str(k)} placeholder={placeholder} autoComplete="off" spellCheck={false} onChange={(e) => set(k, e.target.value)} />
            </Field>
        ),
        secret: (k: string, label: string, { placeholder, hint, optional, size = 'half' }: FieldOptions = {}) => (
            <Field label={label} htmlFor={id(k)} hint={hint} optional={optional} className={SIZE[size]}>
                <PasswordInput id={id(k)} value={str(k)} placeholder={placeholder} autoComplete="new-password" onChange={(e) => set(k, e.target.value)} />
            </Field>
        ),
        number: (k: string, label: string, { placeholder, hint, optional, size = 'one', unit }: FieldOptions & { unit?: string } = {}) => (
            <Field label={label} htmlFor={id(k)} hint={hint} optional={optional} className={SIZE[size]}>
                <NumberInput id={id(k)} value={str(k)} placeholder={placeholder} unit={unit} onChange={(e) => set(k, e.target.value === '' ? '' : Number(e.target.value))} />
            </Field>
        ),
        lines: (k: string, label: string, { placeholder, hint, optional, size = 'half' }: FieldOptions = {}) => (
            <Field label={label} htmlFor={id(k)} hint={hint} optional={optional} className={SIZE[size]}>
                <Textarea id={id(k)} rows={3} className="min-h-0 font-mono" value={str(k)} placeholder={placeholder} spellCheck={false} onChange={(e) => set(k, e.target.value)} />
            </Field>
        ),
        choice: (k: string, label: string, options: { value: string; label: ReactNode }[], fallback: string,
            { hint, size = 'half', numeric }: FieldOptions & { numeric?: boolean } = {}) => (
            <Field label={label} htmlFor={id(k)} hint={hint} className={cn(SIZE[size])}>
                <Select value={str(k) || fallback} onValueChange={(v) => set(k, numeric ? Number(v) : v)}>
                    <SelectTrigger id={id(k)}><SelectValue /></SelectTrigger>
                    <SelectContent>
                        {options.map((o) => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}
                    </SelectContent>
                </Select>
            </Field>
        ),
        /** `on` is how the driver reads the key: some flags are on unless switched off. */
        flag: (k: string, label: string, hint: ReactNode, on = value[k] === true, children?: ReactNode) => (
            <ToggleRow key={k} label={label} hint={hint} checked={on} onChange={(v) => set(k, v)}>{children}</ToggleRow>
        ),
    };
}

/** Whether a key was set to something else than what a new gateway starts with. */
export const changedFrom = (value: Config, defaults: Config, keys: string[]) =>
    keys.some((k) => value[k] !== undefined && value[k] !== null && value[k] !== '' && value[k] !== defaults[k]);
