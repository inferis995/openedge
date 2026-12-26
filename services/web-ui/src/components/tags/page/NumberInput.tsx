import { useState, type ComponentPropsWithoutRef } from 'react';
import { Input } from '@/components/ui/input';
import { numberText, readNumber } from '@/lib/numbers';

const shown = (v: number | null | undefined, factor: number) =>
    (v === null || v === undefined || Number.isNaN(v) ? '' : numberText(Number((v / factor).toPrecision(15))));
const read = (text: string, factor: number): number | null => {
    const n = readNumber(text);
    // What is stored in thousandths is stored whole.
    return factor === 1 || n === null ? n : Math.round(n * factor);
};

/** A figure, written with a comma or a dot. An empty field is null, a text that is not a number NaN. */
export function NumberInput({ value, onValueChange, factor = 1, ...props }: Omit<ComponentPropsWithoutRef<'input'>, 'value' | 'onChange' | 'type'> & {
    value: number | null | undefined;
    onValueChange: (v: number | null) => void;
    /** What is stored for 1 of what is shown. */
    factor?: number;
}) {
    const [text, setText] = useState(() => shown(value, factor));
    // The text follows a value changed from outside, not the one being typed ("3," is 3).
    const [seen, setSeen] = useState(value);
    if (!Object.is(value, seen)) {
        setSeen(value);
        if (!Object.is(read(text, factor), value ?? null)) setText(shown(value, factor));
    }
    return (
        <Input inputMode="decimal" autoComplete="off" value={text} {...props}
            onChange={(e) => { setText(e.target.value); onValueChange(read(e.target.value, factor)); }} />
    );
}
