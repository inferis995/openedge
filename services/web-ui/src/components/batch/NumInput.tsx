import { useState, type ComponentPropsWithoutRef } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { NumberInput } from '@/components/tags/page/NumberInput';
import { numberText } from '@/lib/numbers';
import { typed, UNREADABLE } from './text';

type Rest = Omit<ComponentPropsWithoutRef<typeof Input>, 'value' | 'onChange'>;

/** A figure in a table, where there is no line under it: the reason why it is not one is on the field. */
export function NumInput({ value, onChange, ...props }: Rest & { value?: number | null; onChange: (v: number | null) => void }) {
    const { t } = useTranslation();
    const wrong = Number.isNaN(value);
    return <NumberInput {...props} value={value} onValueChange={onChange} aria-invalid={wrong || undefined} title={wrong ? t('tags.problem.bad_number') : undefined} />;
}

/** "1.5" as the language of the page writes it, anything else as it is. */
const written = (v: string) => (/^-?\d+\.\d+$/.test(v) ? numberText(Number(v)) : v);

/** A value the server keeps as text, a figure more often than not: as the server writes it, UNREADABLE when it could be two figures. */
export function ValueText({ value, onChange, ...props }: Rest & { value: string; onChange: (v: string) => void }) {
    const { t } = useTranslation();
    const [text, setText] = useState(written(value));
    const mine = typed(text) === value;
    const wrong = value === UNREADABLE;
    return (
        <Input autoComplete="off" {...props} title={wrong ? t('tags.problem.bad_number') : undefined} value={mine ? text : written(value)} aria-invalid={wrong || props['aria-invalid']}
            onChange={(e) => { setText(e.target.value); onChange(typed(e.target.value)); }} />
    );
}
