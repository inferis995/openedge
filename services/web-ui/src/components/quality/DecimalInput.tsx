import { useState, type ComponentPropsWithoutRef } from 'react';
import { Input } from '@/components/ui/input';

const parse = (s: string) => Number(s.replace(',', '.')) || 0;

/** A number typed with a comma or a point: the text stays as it is being
 * written ("12,"), the value is the number. Zero is an empty field. */
export function DecimalInput({ value, onValueChange, ...props }: Omit<ComponentPropsWithoutRef<'input'>, 'value' | 'onChange'> & {
    value: number; onValueChange: (n: number) => void;
}) {
    const show = (n: number) => (n ? String(n).replace('.', ',') : '');
    const [text, setText] = useState(show(value));
    if (parse(text) !== value) setText(show(value));
    return <Input {...props} inputMode="decimal" value={text} onChange={(e) => { setText(e.target.value); onValueChange(parse(e.target.value)); }} />;
}
