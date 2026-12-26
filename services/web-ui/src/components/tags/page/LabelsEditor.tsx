import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { numberText, readNumber } from '@/lib/numbers';
import { PairRows } from './PointsEditor';

type Labels = Record<string, string>;
const MAX_LABELS = 256;

/** The way a value of the tag reads: 1, not 1,0 or 01. A text that is not a number stays one: of an Italian "10.000" the server would make ten. */
const key = (v: string) => {
    const n = readNumber(v);
    return Number.isNaN(n) ? v.trim().replace(/\./g, ' ') : String(n ?? '');
};

/** The names by value. The second name of a value goes under that value and a space, for tagProblems to refuse it: it would take the place of the first. */
function named(rows: [string, string][]): Labels {
    const out: Labels = {};
    for (const [v, text] of rows) {
        let k = key(v);
        while (k in out) k += ' ';
        if (text.trim()) out[k] = text.trim();
    }
    return out;
}

/** A name for each value of a tag. A row without a name counts for nothing yet. */
export function LabelsEditor({ labels, onChange, invalid, id }: {
    labels: Labels;
    onChange: (l: Labels) => void;
    /** Something is wrong with the values: those to put right are marked. */
    invalid?: boolean;
    id?: string;
}) {
    const { t } = useTranslation();
    const [rows, setRows] = useState<[string, string][]>(() => Object.entries(labels).sort((a, b) => Number(a[0]) - Number(b[0]))
        .map(([v, text]) => [Number.isFinite(Number(v)) ? numberText(Number(v)) : v, text]));
    const change = (next: [string, string][]) => {
        setRows(next);
        onChange(named(next));
    };
    const wrong = (i: number) => {
        const v = key(rows[i][0]);
        return !!rows[i][1].trim() && (!v || !Number.isFinite(Number(v)) || v in named(rows.slice(0, i)));
    };
    const set = (i: number, row: [string, string]) => change(rows.map((r, k) => (k === i ? row : r)));
    const following = () => {
        const used = rows.map(([v]) => Number(key(v))).filter(Number.isFinite);
        return numberText(used.length ? Math.max(...used) + 1 : 0);
    };
    return (
        <PairRows id={id}
            heads={[t('tagForm.raw_value_label'), t('tagForm.state_name')]}
            rows={rows.map(([v, text], i) => [
                <Input key="v" inputMode="decimal" className="text-right" value={v} aria-invalid={invalid && wrong(i)} aria-label={t('tagForm.label_value', { n: i + 1 })} onChange={(e) => set(i, [e.target.value, text])} />,
                <Input key="t" value={text} maxLength={100} placeholder={t('tagForm.label_text_placeholder')} aria-label={t('tagForm.label_text', { n: i + 1 })}
                    onChange={(e) => set(i, [v, e.target.value])} />,
            ])}
            onAdd={rows.length < MAX_LABELS ? () => change([...rows, [following(), '']]) : undefined} addLabel={t('tagForm.label_add')}
            onRemove={(i) => change(rows.filter((_, k) => k !== i))} removeLabel={(i) => t('tagForm.label_remove', { value: rows[i][0] })} />
    );
}
