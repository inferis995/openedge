import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { Incident, IncidentInput } from '@/api/incidents';
import { FormPart, InfoField, RowsEditor } from '@/components/incidents/common';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';

/** What the incident taught, and the gaps to carry into the assessment. */
export function LessonsForm({ x, manager, onSave, saving }: { x: Incident; manager: boolean; onSave: (b: IncidentInput) => void; saving: boolean }) {
    const { t } = useTranslation();
    const [l, setL] = useState(x.lessons);
    const [asm, setAsm] = useState(x.assessment_id ? String(x.assessment_id) : '');
    return (
        <form className="rounded-lg border bg-card" onSubmit={(e) => { e.preventDefault(); onSave({ lessons: l, assessment_id: asm ? Number(asm) : 0 } as IncidentInput); }}>
            <fieldset disabled={!manager} className="min-w-0 divide-y">
                <FormPart title={t('nis2.les.what')} description={t('nis2.les.help')}>
                    {(['summary', 'root_cause', 'what_worked', 'improve'] as const).map((k) => (
                        <Field key={k} label={t(`nis2.les.${k}`)} htmlFor={`l-${k}`}>
                            <Textarea id={`l-${k}`} rows={4} value={l[k] ?? ''} onChange={(e) => setL({ ...l, [k]: e.target.value })} />
                        </Field>
                    ))}
                </FormPart>
                <FormPart title={t('nis2.les.gaps')} description={t('nis2.les.gaps_part')}>
                    <InfoField id="l-asm" label={t('nis2.les.assessment')} help={t('nis2.les.assessment_help')}
                        hint={x.assessment_id ? <Link className="font-medium text-primary hover:underline" to={`/assessments/${x.assessment_id}`}>{t('nis2.les.open_assessment', { number: x.assessment_number || `#${x.assessment_id}` })}</Link> : undefined}>
                        <Input id="l-asm" type="number" min={0} value={asm} onChange={(e) => setAsm(e.target.value)} className="w-32" />
                    </InfoField>
                    <RowsEditor label={t('nis2.les.gaps_list')} help={t('nis2.les.gaps_help')} rows={l.gaps ?? []} ro={!manager} blank={{ framework: 'nis2', question_id: '', note: '' }} className="sm:col-span-2"
                        addLabel={t('nis2.les.gaps_add')} onChange={(rows) => setL({ ...l, gaps: rows })}
                        render={(g, upd) => (<>
                            <Input aria-label={t('nis2.les.question')} value={g.question_id ?? ''} onChange={(e) => upd({ ...g, question_id: e.target.value })} className="w-36 font-mono" placeholder="NIS2-B-01" />
                            <Input aria-label={t('nis2.note')} value={g.note} onChange={(e) => upd({ ...g, note: e.target.value })} placeholder={t('nis2.les.gap_note')} className="min-w-48 flex-1" />
                        </>)} />
                </FormPart>
            </fieldset>
            {manager && <div className="flex justify-end border-t px-4 py-3 sm:px-5"><Button type="submit" disabled={saving}>{t('common.save')}</Button></div>}
        </form>
    );
}
