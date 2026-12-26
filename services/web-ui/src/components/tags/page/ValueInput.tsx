import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { numberText, readNumber } from '@/lib/numbers';
import type { Tag } from '@/types';
import { WithUnit } from './WithUnit';

const OTHER = 'other';

/**
 * A value of the tag, as its type takes it: On or Off, a figure with its unit,
 * a text. A tag with named states offers those, and any other figure too: not
 * all of its values need a name.
 */
export function ValueInput({ id, label, tag, value, onValueChange, invalid }: {
    id: string; label: string; tag: Tag; value: string; onValueChange: (v: string) => void; invalid?: boolean;
}) {
    const { t } = useTranslation();
    const states = tag.data_type === 'STRING' ? [] : Object.entries(tag.value_labels ?? {});
    const state = states.find(([v]) => Number(v) === readNumber(value))?.[0];
    const [other, setOther] = useState(value !== '' && state === undefined);
    if (tag.data_type === 'BOOL') {
        return (
            <Segmented label={label} value={value} onValueChange={onValueChange} className="w-full"
                options={[{ value: 'true', label: tag.value_labels?.['1'] ?? 'On' }, { value: 'false', label: tag.value_labels?.['0'] ?? 'Off' }]} />
        );
    }
    const field = (named: { id: string } | { 'aria-label': string; autoFocus: true }) => (
        <WithUnit unit={tag.eu_unit}>
            <Input {...named} autoComplete="off" inputMode={tag.data_type === 'STRING' ? undefined : 'decimal'} aria-invalid={invalid}
                value={value} onChange={(e) => onValueChange(e.target.value)} />
        </WithUnit>
    );
    if (states.length === 0) return field({ id });
    return (
        <div className="grid gap-2">
            <NativeSelect id={id} className="w-full" value={other ? OTHER : state ?? ''} aria-invalid={!other && invalid}
                onChange={(e) => {
                    setOther(e.target.value === OTHER);
                    onValueChange(e.target.value === OTHER ? '' : numberText(Number(e.target.value)));
                }}>
                <option value="" disabled>{t('tagWrite.choose')}</option>
                {states.map(([v, name]) => <option key={v} value={v}>{name} ({v})</option>)}
                <option value={OTHER}>{t('tagWrite.other')}</option>
            </NativeSelect>
            {other && field({ 'aria-label': label, autoFocus: true })}
        </div>
    );
}
