import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { formatLiveValue } from '@/lib/format';
import { convert, reversible } from '@/lib/tagScaling';
import { qualityLabel } from '@/lib/quality';
import type { TagFields } from '@/types';
import { problemText, type Problems } from '../tagFields';
import { NumberInput } from './NumberInput';
import { PointsEditor } from './PointsEditor';
import { WithUnit } from './WithUnit';

type Way = 'none' | TagFields['scaling_mode'];
const WAYS: Way[] = ['none', 'linear', 'sqrt', 'table'];

/** What the device gives and what it is worth: the scale or the table, with the figures worked out as a check. */
export function ConversionFields({ tag, patch, problems }: { tag: TagFields; patch: (p: Partial<TagFields>) => void; problems: Problems }) {
    const { t } = useTranslation();
    const way: Way = tag.scaling_enabled ? tag.scaling_mode : 'none';
    const table = tag.scaling_table ?? [];
    const pick = (w: Way) => patch(w === 'none' ? { scaling_enabled: false } : {
        scaling_enabled: true, scaling_mode: w,
        // The table starts from the ends of the scale.
        ...(w === 'table' && table.length === 0 && { scaling_table: [[tag.scaling_raw_min, tag.scaling_eu_min], [tag.scaling_raw_max, tag.scaling_eu_max]] }),
    });
    return (
        <>
            <Field label={t('tagForm.conversion')} htmlFor="tag-conversion">
                <NativeSelect id="tag-conversion" className="w-full" value={way} onChange={(e) => pick(e.target.value as Way)}>
                    {WAYS.map((w) => <option key={w} value={w}>{t(`tagForm.conversion_${w}`)}</option>)}
                </NativeSelect>
            </Field>
            {(way === 'linear' || way === 'sqrt') && <Scale tag={tag} patch={patch} problems={problems} />}
            {way === 'table' && (
                <div className="space-y-1.5">
                    <PointsEditor points={table} unit={tag.eu_unit} invalid={!!problems.scaling_table} onChange={(p) => patch({ scaling_table: p })} />
                    {problems.scaling_table
                        ? <Wrong>{problemText(t, problems.scaling_table)}</Wrong>
                        : tag.write_access !== 'none' && table.length > 1 && !reversible(table) && <p className="text-xs text-muted-foreground">{t('tagForm.table_one_way')}</p>}
                </div>
            )}
            {way !== 'none' && <TryValue tag={tag} />}
        </>
    );
}

const Wrong = ({ children }: { children: ReactNode }) => <p role="alert" className="text-xs font-medium text-status-critical">{children}</p>;

/** Each cell of the scale, by the row and the column it is in. */
const ENDS = {
    scaling_raw_min: ['raw_start', 'raw_value'], scaling_raw_max: ['raw_end', 'raw_value'],
    scaling_eu_min: ['raw_start', 'converted'], scaling_eu_max: ['raw_end', 'converted'],
} as const;
type End = keyof typeof ENDS;

/** The two ends of the signal and what they are worth, with the middle worked out. */
function Scale({ tag, patch, problems }: { tag: TagFields; patch: (p: Partial<TagFields>) => void; problems: Problems }) {
    const { t } = useTranslation();
    const cellName = (name: End) => `${t(`tagForm.${ENDS[name][0]}`)}, ${t(`tagForm.${ENDS[name][1]}`).toLowerCase()}`;
    const input = (name: End) => (
        <NumberInput id={`tag-${name}`} value={tag[name]} aria-label={cellName(name)} aria-invalid={!!problems[name]} className="text-right"
            onValueChange={(v) => patch({ [name]: v } as Partial<TagFields>)} />
    );
    const middle = (tag.scaling_raw_min + tag.scaling_raw_max) / 2;
    const row = 'grid grid-cols-[minmax(4.5rem,0.7fr)_1fr_1fr] items-center gap-3 px-3 py-2';
    return (
        <div className="space-y-1.5">
            <div className="divide-y rounded-md border text-sm">
                <div className={`${row} rounded-t-md bg-muted/70 text-right text-xs font-semibold text-muted-foreground`}>
                    <span /><span>{t('tagForm.raw_value')}</span><span>{t('tagForm.converted')}{tag.eu_unit && ` (${tag.eu_unit})`}</span>
                </div>
                <div className={row}><span>{t('tagForm.raw_start')}</span>{input('scaling_raw_min')}{input('scaling_eu_min')}</div>
                <div className={`${row} text-muted-foreground`}>
                    <span>{t('tagForm.raw_middle')}</span>
                    <span className="px-3 text-right">{Number.isFinite(middle) ? formatLiveValue(middle) : '–'}</span>
                    <span className="px-3 text-right">{formatConverted(tag, middle)}</span>
                </div>
                <div className={row}><span>{t('tagForm.raw_end')}</span>{input('scaling_raw_max')}{input('scaling_eu_max')}</div>
            </div>
            {(Object.keys(ENDS) as End[]).map((name) => problems[name] && <Wrong key={name}>{cellName(name)}: {problemText(t, problems[name])}</Wrong>)}
        </div>
    );
}

function formatConverted(tag: TagFields, raw: number | null): string {
    const value = raw === null || !Number.isFinite(raw) ? null : convert(raw, tag).value;
    return value === null ? '–' : formatLiveValue(value, tag.eu_decimals);
}

/** Any reading, and what the platform would make of it. */
function TryValue({ tag }: { tag: TagFields }) {
    const { t } = useTranslation();
    const [raw, setRaw] = useState<number | null>(null);
    const ready = raw !== null && Number.isFinite(raw);
    const reason = ready ? convert(raw, tag).reason : undefined;
    return (
        <div className="grid grid-cols-2 gap-4">
            <Field label={t('tagForm.try')} htmlFor="tag-try"><NumberInput id="tag-try" value={raw} onValueChange={setRaw} /></Field>
            <Field label={t('tagForm.try_result')}>
                <WithUnit unit={ready ? tag.eu_unit : undefined}>
                    <output htmlFor="tag-try" className="flex h-9 items-center text-sm font-semibold max-sm:h-11">
                        {formatConverted(tag, raw)}{reason && <span className="ml-2 text-xs font-medium text-status-warning">{qualityLabel(t, 1, reason)}</span>}
                    </output>
                </WithUnit>
            </Field>
        </div>
    );
}
