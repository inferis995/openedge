import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { readNumber } from '@/lib/historyFormat';
import { splitTime, TIME_UNITS, type TimeUnit } from '@/lib/storageSettings';
import { typedNumber } from './typedNumber';

/**
 * A length of time: a number and its unit. What is written is given as
 * milliseconds: 0 when it is empty, NaN when it is not a number.
 */
export function TimeField({ id, label, value, onChange, units, unit: first, disabled, invalid, placeholder }: {
    id: string;
    /** What the time is of, for who cannot see the name above the two controls. */
    label: string;
    value: number;
    onChange: (ms: number) => void;
    units: readonly TimeUnit[];
    /** The unit an empty field starts with. */
    unit: TimeUnit;
    disabled?: boolean;
    invalid?: boolean;
    placeholder?: string;
}) {
    const { t, i18n } = useTranslation();
    const written = (ms: number) => (ms > 0 ? typedNumber(splitTime(ms, units).n, i18n.language) : '');
    const [text, setText] = useState(() => written(value));
    const [unit, setUnit] = useState<TimeUnit>(() => (value > 0 ? splitTime(value, units).unit : first));
    // What is given back is what was typed, until the value changes from outside.
    const [given, setGiven] = useState(value);
    if (!Object.is(given, value)) {
        setGiven(value);
        setText(written(value));
        if (value > 0) setUnit(splitTime(value, units).unit);
    }
    const send = (s: string, u: TimeUnit) => {
        const n = s.trim() === '' ? 0 : readNumber(s);
        const ms = n === null || n < 0 ? NaN : Math.round(n * TIME_UNITS[u]);
        setText(s);
        setUnit(u);
        setGiven(ms);
        onChange(ms);
    };
    return (
        <div className="flex gap-2">
            <Input id={id} inputMode="decimal" autoComplete="off" value={text} disabled={disabled} aria-invalid={invalid || undefined}
                placeholder={placeholder} onChange={(e) => send(e.target.value, unit)} className="min-w-0 flex-1" />
            <NativeSelect value={unit} disabled={disabled} aria-label={t('historyStorage.fields.unit_of', { name: label })}
                onChange={(e) => send(text, e.target.value as TimeUnit)} className="w-32 shrink-0">
                {units.map((u) => <option key={u} value={u}>{t(`historyStorage.fields.unit.${u}`)}</option>)}
            </NativeSelect>
        </div>
    );
}
