import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi, type Characteristic } from '@/api/mes';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { parseValues } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/mes/common';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';

/** A subgroup of a characteristic typed by an operator: its values (X̄ and
 * I-MR charts), or the units inspected and the defects (p, np, c). Big
 * inputs: it is filled on the tablet too. */
export function SampleForm({ c, onDone }: { c: Characteristic; onDone?: () => void }) {
    const { t } = useTranslation();
    const variables = c.chart === 'xbar_r' || c.chart === 'xbar_s' || c.chart === 'imr';
    const n = c.chart === 'imr' ? 1 : c.subgroup_size;
    const [cells, setCells] = useState<string[]>(Array(variables ? n : 0).fill(''));
    const [size, setSize] = useState(c.subgroup_size > 0 ? String(c.subgroup_size) : '');
    const [defects, setDefects] = useState('');
    const cf = useCustomForm('quality_sample');
    const send = useMutation({
        mutationFn: () => {
            const custom = cf.payload();
            if (variables) {
                const vals = parseValues(cells.join(' '));
                if (!vals || vals.length !== n) throw new Error(t('mes.spc.need_values', { count: n }));
                return mesApi.addSample(c.id, { values: vals, custom });
            }
            return mesApi.addSample(c.id, { sample_size: Number(size) || undefined, defects: Number(defects) || 0, custom });
        },
        onSuccess: (r) => {
            setCells(Array(variables ? n : 0).fill(''));
            setDefects('');
            cf.reset();
            if (r.violations.length) showApiError(new Error(r.violations.map((v) => t(`vx.spc.rules.${v}`)).join('; ')), t('mes.spc.out_of_control'));
            else showApiSuccess(t('mes.spc.sample_ok'));
            onDone?.();
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('mes.spc.sample_failed')); },
    });
    return (
        <div className="space-y-3">
            {variables ? (
                <div className="grid grid-cols-[repeat(auto-fill,minmax(5rem,1fr))] gap-2">
                    {cells.map((v, i) => (
                        <Input key={i} inputMode="decimal" className="h-12 text-lg" placeholder={`x${i + 1}`} aria-label={`${c.name} x${i + 1}`} value={v}
                            onChange={(e) => setCells(cells.map((x, j) => (j === i ? e.target.value : x)))} />
                    ))}
                </div>
            ) : (
                <div className="grid grid-cols-2 gap-2">
                    {c.chart !== 'c' && <Field label={t('mes.spc.inspected')}><Input inputMode="numeric" className="h-12 text-lg" value={size} onChange={(e) => setSize(e.target.value)} /></Field>}
                    <Field label={c.chart === 'c' ? t('mes.spc.defects') : t('mes.spc.defectives')}><Input inputMode="numeric" className="h-12 text-lg" value={defects} onChange={(e) => setDefects(e.target.value)} /></Field>
                </div>
            )}
            {cf.has && <CustomFieldsForm {...cf.formProps} idPrefix={`sample-cf-${c.id}`} columns={1} />}
            <Button variant="outline" className="h-12 w-full text-base" disabled={send.isPending} onClick={() => { if (cf.validate()) send.mutate(); }}>{t('mes.spc.record_sample')}</Button>
        </div>
    );
}
