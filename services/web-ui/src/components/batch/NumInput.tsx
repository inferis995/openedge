import { useState, type ComponentPropsWithoutRef } from 'react';
import { Input } from '@/components/ui/input';
import { typed } from './text';

const read = (s: string): number | null => {
    const n = Number(typed(s));
    return s.trim() === '' || Number.isNaN(n) ? null : n;
};

/**
 * A figure being typed. It keeps the text as it is written: turned into a
 * number at every key, "0." became "0" again and 0.6 could not be typed.
 */
export function NumInput({ value, onChange, ...props }: Omit<ComponentPropsWithoutRef<typeof Input>, 'value' | 'onChange'> & {
    value?: number | null;
    onChange: (v: number | null) => void;
}) {
    const [text, setText] = useState(value == null ? '' : String(value));
    const same = (read(text) ?? 0) === (value ?? 0);
    return (
        <Input inputMode="decimal" {...props} value={same ? text : value == null ? '' : String(value)}
            aria-invalid={same && text.trim() !== '' && read(text) === null ? true : undefined}
            onChange={(e) => { setText(typed(e.target.value)); onChange(read(e.target.value)); }} />
    );
}
