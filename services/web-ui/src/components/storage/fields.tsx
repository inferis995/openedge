// The controls of the storage settings, one by one: the form of a tag shows
// them all, the change of many tags only those that are being changed.
import { useId, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { StorageMode } from '@/api/history';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { readNumber } from '@/lib/historyFormat';
import { DEFAULT_MAX_INTERVAL_S, timeWords, type StorageError, type StorageValue } from '@/lib/storageSettings';
import { cn } from '@/lib/utils';
import { TimeField } from './TimeField';
import { typedNumber } from './typedNumber';

const MODES: StorageMode[] = ['change', 'all', 'interval'];
const LINES = ['auto', 'linear', 'step'] as const;

function useError(error: StorageError | undefined) {
    const { t } = useTranslation();
    return error && t(`historyStorage.errors.${error}`);
}

export function ModeField({ value, onChange, disabled }: { value: StorageMode | undefined; onChange: (m: StorageMode) => void; disabled?: boolean }) {
    const { t } = useTranslation();
    const id = useId();
    return (
        <RadioGroup value={value ?? ''} onValueChange={(m) => onChange(m as StorageMode)} disabled={disabled}
            aria-label={t('historyStorage.fields.when')} className="grid gap-0 divide-y overflow-hidden rounded-md border">
            {MODES.map((m) => (
                <label key={m} htmlFor={`${id}-${m}`}
                    className={cn('flex min-h-11 items-start gap-3 px-3 py-2', value === m ? 'bg-primary/8' : !disabled && 'hover:bg-accent', !disabled && 'cursor-pointer')}>
                    <RadioGroupItem id={`${id}-${m}`} value={m} className="mt-1" />
                    <span className="min-w-0 text-sm">
                        <span className="font-medium">{t(`historyStorage.mode.${m}.name`)}</span>
                        <span className="block text-xs text-muted-foreground">{t(`historyStorage.mode.${m}.about`)}</span>
                    </span>
                </label>
            ))}
        </RadioGroup>
    );
}

interface PieceProps<T> {
    value: T;
    onChange: (v: T) => void;
    error?: StorageError;
    disabled?: boolean;
    /** Beside the name, when a check box in front of it already says it. */
    bare?: boolean;
}

/** A control under its name, or alone when what is around it already names it. */
function Named({ bare, label, id, hint, error, children }: { bare?: boolean; label: string; id: string; hint?: ReactNode; error?: ReactNode; children: ReactNode }) {
    if (!bare) return <Field label={label} htmlFor={id} hint={hint} error={error}>{children}</Field>;
    return (
        <div className="grid gap-1.5">
            {children}
            {error ? <p role="alert" className="text-xs font-medium text-status-critical">{error}</p>
                : hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

export function DeadbandField({ value, onChange, unit, error, disabled, bare }: PieceProps<number> & { unit: string }) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const written = (v: number) => (v > 0 ? typedNumber(v, i18n.language) : '');
    const [text, setText] = useState(() => written(value));
    const [given, setGiven] = useState(value);
    if (!Object.is(given, value)) {
        setGiven(value);
        setText(written(value));
    }
    const label = t('historyStorage.fields.deadband');
    return (
        <Named bare={bare} label={label} id={id} error={useError(error)} hint={t('historyStorage.fields.deadband_hint')}>
            <div className="relative">
                <Input id={id} aria-label={bare ? label : undefined} inputMode="decimal" autoComplete="off" value={text} disabled={disabled}
                    aria-invalid={error ? true : undefined} placeholder="0" className={unit ? 'pr-16' : undefined}
                    onChange={(e) => {
                        const v = e.target.value.trim() === '' ? 0 : readNumber(e.target.value) ?? NaN;
                        setText(e.target.value);
                        setGiven(v);
                        onChange(v);
                    }} />
                {unit && <span className="pointer-events-none absolute inset-y-0 right-3 flex max-w-14 items-center truncate text-sm text-muted-foreground">{unit}</span>}
            </div>
        </Named>
    );
}

/** The shortest time between two readings: for a tag stored at an interval, the interval. */
export function LeastField({ value, onChange, interval, error, disabled, bare }: PieceProps<number> & { interval: boolean }) {
    const { t } = useTranslation();
    const id = useId();
    const label = t(interval ? 'historyStorage.fields.every' : 'historyStorage.fields.least');
    return (
        <Named bare={bare} label={label} id={id} error={useError(error)} hint={t(interval ? 'historyStorage.fields.every_hint' : 'historyStorage.fields.least_hint')}>
            <TimeField id={id} label={label} value={value} onChange={onChange} disabled={disabled} invalid={!!error}
                units={['ms', 's', 'min', 'h']} unit="s" placeholder={interval ? undefined : t('historyStorage.fields.no_limit')} />
        </Named>
    );
}

/** The longest time between two readings: the installation's, never, or the tag's own. */
export function MostField({ value, onChange, defaultMaxS, error, disabled, bare }: PieceProps<number | null> & {
    /** null where the installation's own is being set. */
    defaultMaxS: number | null;
}) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const kind = value === null ? 'default' : value === 0 ? 'never' : 'own';
    const label = t(defaultMaxS === null ? 'historyStorage.installation.most' : 'historyStorage.fields.most');
    const byDefault = defaultMaxS ? timeWords(defaultMaxS * 1000, i18n.language, t) : t('historyStorage.fields.most_never_short');
    return (
        <Named bare={bare} label={label} id={id} error={useError(error)}
            hint={t(kind === 'never' ? 'historyStorage.fields.most_never_hint' : 'historyStorage.fields.most_hint')}>
            <NativeSelect id={id} aria-label={bare ? label : undefined} value={kind} disabled={disabled} className="w-full"
                onChange={(e) => {
                    const to = e.target.value;
                    onChange(to === 'default' ? null : to === 'never' ? 0 : defaultMaxS || DEFAULT_MAX_INTERVAL_S);
                }}>
                {defaultMaxS !== null && <option value="default">{t('historyStorage.fields.most_default', { time: byDefault })}</option>}
                <option value="own">{t(defaultMaxS === null ? 'historyStorage.fields.most_also_same' : 'historyStorage.fields.most_own')}</option>
                <option value="never">{t('historyStorage.fields.most_never')}</option>
            </NativeSelect>
            {kind === 'own' && (
                // Emptied while it is being written it is wrong, not 0: that would be "never".
                <TimeField id={`${id}-own`} label={label} value={(value ?? 0) * 1000} onChange={(ms) => onChange(ms > 0 ? Math.max(1, Math.round(ms / 1000)) : NaN)}
                    disabled={disabled} invalid={!!error} units={['s', 'min', 'h', 'd']} unit="min" />
            )}
        </Named>
    );
}

export function LineField({ value, onChange, auto, disabled, bare }: PieceProps<StorageValue['trend_line']> & {
    /** What "automatic" comes to for this tag, when it is known. */
    auto?: 'linear' | 'step';
}) {
    const { t } = useTranslation();
    const id = useId();
    const label = t('historyStorage.fields.line');
    const hint = value === 'auto' ? (auto ? t(`historyStorage.line.auto_${auto}`) : t('historyStorage.line.auto_about')) : t(`historyStorage.line.${value}_about`);
    return (
        <Named bare={bare} label={label} id={id} hint={hint}>
            <Segmented value={value} onValueChange={onChange} label={label}
                options={LINES.map((l) => ({ value: l, label: t(`historyStorage.line.${l}`), disabled }))} />
        </Named>
    );
}
