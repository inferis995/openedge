import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { incidentsApi, type Answer, type Incident, type Meta, type ServiceLevel } from '@/api/incidents';
import { useLang } from '@/components/incidents/shared';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { reportedToCSIRT, suggest } from '@/lib/incidents';

type Criterion = Meta['criteria'][number];
const GROUPS: Criterion['group'][] = ['directive', 'acn', 'ir2690'];

/** The criteria judged on thresholds the organization set, and which ones. */
const LEVELS_OF: Record<string, ServiceLevel['kind'] | undefined> = { acn_service_levels: 'service', acn_essential_extra: 'access' };

/** The thresholds set in the module's settings, next to the question they answer. */
function Levels({ list, manager }: { list: ServiceLevel[]; manager: boolean }) {
    const { t } = useTranslation();
    if (list.length === 0) {
        return (
            <p className="mt-1.5 text-sm text-muted-foreground">{t('nis2.sig.no_levels')}{' '}
                {manager && <Link to="/settings/modules/nis2" className="font-medium text-primary hover:underline">{t('nis2.sig.set_levels')}</Link>}
            </p>
        );
    }
    return (
        <dl className="mt-1.5 space-y-0.5 border-l-2 pl-3 text-sm">
            {list.map((l, i) => (
                <div key={i} className="flex flex-wrap gap-x-2">
                    <dt className="font-medium">{l.name}</dt>
                    <dd>{l.measure ? `${l.measure}: ${l.threshold}` : l.threshold}</dd>
                </div>
            ))}
        </dl>
    );
}

/** The criteria of the law one by one, and beside them what they suggest and the decision a person takes. */
export function SignificanceForm({ org, x, meta, manager, onDone }: { org: number; x: Incident; meta: Meta; manager: boolean; onDone: () => void }) {
    const { t } = useTranslation();
    const lang = useLang();
    const [answers, setAnswers] = useState<Record<string, Answer | undefined>>(x.significance.answers ?? {});
    const [rationale, setRationale] = useState(x.significance.rationale ?? '');
    const essential = meta.entity_type === 'essential';
    const s = suggest(meta.criteria, answers, essential);
    const save = useMutation({
        mutationFn: (significant?: boolean) => incidentsApi.significance(org, x.id, {
            answers: Object.fromEntries(Object.entries(answers).filter(([, v]) => !!v)) as Record<string, Answer>, rationale, significant }),
        onSuccess: () => { toast.success(t('common.saved')); onDone(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const question = (c: Criterion) => (
        <li key={c.key} className="grid items-start gap-x-6 gap-y-2 py-3 md:grid-cols-[minmax(0,1fr)_auto]">
            <div className="min-w-0 text-sm">
                <p>{c.text[lang]}</p>
                {c.note && <p className="mt-0.5 text-muted-foreground">{c.note[lang]}</p>}
                {LEVELS_OF[c.key] && <Levels list={(meta.service_levels ?? []).filter((l) => l.kind === LEVELS_OF[c.key])} manager={manager} />}
                <p className="mt-1 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                    {c.ref}{c.uncertain && <Badge variant="outline">{t('nis2.to_verify')}</Badge>}
                </p>
            </div>
            <Segmented<Answer | ''> value={answers[c.key] ?? ''} onValueChange={(v) => { if (v) setAnswers((a) => ({ ...a, [c.key]: v })); }} label={c.text[lang]}
                options={(['yes', 'no', 'unknown'] as const).map((v) => ({ value: v, label: t(`nis2.answer.${v}`) }))} />
        </li>
    );
    return (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_22rem]">
            <fieldset disabled={!manager} className="min-w-0 divide-y rounded-lg border bg-card">
                <legend className="sr-only">{t('nis2.tab.significance')}</legend>
                <p className="px-4 py-3 text-sm text-muted-foreground sm:px-5">{t('nis2.sig.help')}</p>
                {GROUPS.map((g) => {
                    const list = meta.criteria.filter((c) => c.group === g && (!c.essential_only || essential));
                    return list.length > 0 && (
                        <section key={g} className="px-4 pt-4 sm:px-5">
                            <h3 className="text-base font-semibold">{t(`nis2.sig.group_${g}`)}</h3>
                            {list.every((c) => !c.binding) && <p className="text-sm text-muted-foreground">{t('nis2.sig.guidance')}</p>}
                            <ul className="divide-y">{list.map(question)}</ul>
                        </section>
                    );
                })}
            </fieldset>
            <section className="space-y-4 rounded-lg border bg-card p-4 sm:p-5 lg:sticky lg:top-4">
                <h3 className="text-base font-semibold">{t('nis2.sig.decision')}</h3>
                {x.significant !== null && (
                    <p className="text-sm">{t('nis2.sig.decided', { decision: t(x.significant ? 'nis2.sig.significant' : 'nis2.sig.not_significant') })}
                        {x.significance_by && <span className="block text-muted-foreground">{x.significance_by}</span>}
                    </p>
                )}
                <div className="text-sm">
                    <p>{t('nis2.sig.suggestion')}: <span className="font-semibold">{t(`nis2.sig.verdict_${s.verdict}`)}</span></p>
                    {s.unknown.length > 0 && <p className="text-muted-foreground">{t('nis2.sig.unknown_left', { count: s.unknown.length })}</p>}
                </div>
                <Field label={t('nis2.sig.rationale')} htmlFor="sig-rat">
                    <Textarea id="sig-rat" rows={3} value={rationale} onChange={(e) => setRationale(e.target.value)} disabled={!manager} />
                </Field>
                {manager && (
                    <div className="grid gap-2">
                        <div className="grid grid-cols-2 gap-2">
                            <Button onClick={() => save.mutate(true)} disabled={save.isPending}>{t('nis2.sig.decide_yes')}</Button>
                            <Button variant="outline" onClick={() => save.mutate(false)} disabled={save.isPending || reportedToCSIRT(x.reports)}>{t('nis2.sig.decide_no')}</Button>
                        </div>
                        <Button variant="ghost" onClick={() => save.mutate(undefined)} disabled={save.isPending}>{t('nis2.sig.save_answers')}</Button>
                    </div>
                )}
                <p className="text-xs text-muted-foreground">{t('nis2.sig.not_legal')}</p>
            </section>
        </div>
    );
}
