import { useState, type ComponentPropsWithoutRef } from 'react';
import { Input } from '@/components/ui/input';
import { numberText, readNumber } from '@/lib/numbers';

const parse = (s: string) => readNumber(s) ?? 0;

/** A number typed with a comma or a point: the text stays as it is being
 * written ("12,"), the value is the number, NaN when it is not one. Zero is
 * an empty field. */
export function DecimalInput({ value, onValueChange, ...props }: Omit<ComponentPropsWithoutRef<'input'>, 'value' | 'onChange'> & {
    value: number; onValueChange: (n: number) => void;
}) {
    const show = (n: number) => (n ? numberText(n) : '');
    const [text, setText] = useState(show(value));
    const [seen, setSeen] = useState(value);
    if (!Object.is(value, seen)) {
        setSeen(value);
        if (!Object.is(parse(text), value)) setText(show(value));
    }
    return <Input {...props} inputMode="decimal" value={text} aria-invalid={Number.isNaN(value)} onChange={(e) => { setText(e.target.value); onValueChange(parse(e.target.value)); }} />;
}
