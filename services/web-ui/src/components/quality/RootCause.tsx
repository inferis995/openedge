import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowRight, Plus, X } from 'lucide-react';
import { SIX_M, type SixM, type Why } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

// The two root cause tools of D4: the 5 Whys, a chain of questions each
// asking why of the answer before, and the Ishikawa (fishbone) diagram, the
// causes sorted into the 6M with the problem at the head.

/** The 5 Whys: each step's question starts from the answer above. */
export function FiveWhys({ value, onChange, readOnly }: { value: Why[]; onChange: (w: Why[]) => void; readOnly?: boolean }) {
    const { t } = useTranslation();
    const steps = value.length ? value : [{ question: '', answer: '' }];
    const set = (i: number, patch: Partial<Why>) => onChange(steps.map((w, j) => (j === i ? { ...w, ...patch } : w)));
    return (
        <ol className="space-y-2">
            {steps.map((w, i) => (
                <li key={i} className="grid gap-2 rounded-md border p-2 sm:grid-cols-[auto_1fr_1fr_auto] sm:items-center">
                    <span className="flex h-8 w-8 items-center justify-center rounded-full bg-primary/10 text-sm font-semibold text-primary" aria-hidden>{i + 1}</span>
                    <Input aria-label={t('qnc.rca.why_n', { n: i + 1 })} readOnly={readOnly} value={w.question}
                        placeholder={i === 0 ? t('qnc.rca.first_why') : t('qnc.rca.next_why', { answer: steps[i - 1].answer || '…' })}
                        onChange={(e) => set(i, { question: e.target.value })} />
                    <Input aria-label={t('qnc.rca.because_n', { n: i + 1 })} readOnly={readOnly} value={w.answer} placeholder={t('qnc.rca.because')}
                        onChange={(e) => set(i, { answer: e.target.value })} />
                    {!readOnly && (
                        <Button type="button" variant="ghost" size="icon" aria-label={t('qnc.rca.remove_step', { n: i + 1 })} disabled={steps.length === 1}
                            onClick={() => onChange(steps.filter((_, j) => j !== i))}><X className="h-4 w-4" aria-hidden /></Button>
                    )}
                </li>
            ))}
            {!readOnly && steps.length < 7 && (
                <Button type="button" variant="outline" size="sm" className="gap-1"
                    onClick={() => onChange([...steps, { question: steps[steps.length - 1].answer ? t('qnc.rca.why_q', { answer: steps[steps.length - 1].answer }) : '', answer: '' }])}>
                    <Plus className="h-4 w-4" aria-hidden />{t('qnc.rca.add_why')}
                </Button>
            )}
        </ol>
    );
}

function Bone({ cat, causes, onChange, readOnly }: { cat: SixM; causes: string[]; onChange: (c: string[]) => void; readOnly?: boolean }) {
    const { t } = useTranslation();
    const [text, setText] = useState('');
    const add = () => { if (text.trim()) { onChange([...causes, text.trim()]); setText(''); } };
    return (
        <div className="rounded-md border bg-card p-2">
            <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t(`qnc.six_m.${cat}`)}</div>
            <ul className="space-y-1">
                {causes.map((c, i) => (
                    <li key={i} className="flex items-start justify-between gap-1 text-sm">
                        <span className="min-w-0 break-words">• {c}</span>
                        {!readOnly && (
                            <button type="button" className="text-muted-foreground hover:text-status-critical" aria-label={t('qnc.rca.remove_cause', { cause: c })}
                                onClick={() => onChange(causes.filter((_, j) => j !== i))}><X className="h-3.5 w-3.5" aria-hidden /></button>
                        )}
                    </li>
                ))}
            </ul>
            {!readOnly && (
                <form className="mt-1 flex gap-1" onSubmit={(e) => { e.preventDefault(); add(); }}>
                    <Input className="h-8 text-sm" value={text} aria-label={t('qnc.rca.add_cause_to', { cat: t(`qnc.six_m.${cat}`) })}
                        placeholder={t('qnc.rca.add_cause')} onChange={(e) => setText(e.target.value)} />
                    <Button type="submit" size="sm" variant="outline" className="h-8 px-2" aria-label={t('qnc.rca.add_cause')}><Plus className="h-4 w-4" aria-hidden /></Button>
                </form>
            )}
        </div>
    );
}

/** The fishbone: three categories above the spine, three below, the problem
 * at the head on the right. On a phone the bones stack. */
export function Ishikawa({ value, onChange, problem, readOnly }: {
    value: Partial<Record<SixM, string[]>>; onChange: (v: Partial<Record<SixM, string[]>>) => void; problem: string; readOnly?: boolean;
}) {
    const { t } = useTranslation();
    const top: SixM[] = SIX_M.slice(0, 3);
    const bottom: SixM[] = SIX_M.slice(3);
    const set = (cat: SixM, c: string[]) => onChange({ ...value, [cat]: c });
    return (
        <figure className="space-y-2" aria-label={t('qnc.rca.ishikawa')}>
            <div className="grid gap-2 md:grid-cols-[1fr_auto]">
                <div className="space-y-2">
                    <div className="grid gap-2 sm:grid-cols-3">{top.map((c) => <Bone key={c} cat={c} causes={value[c] ?? []} onChange={(x) => set(c, x)} readOnly={readOnly} />)}</div>
                    <div className="relative hidden h-3 md:block" aria-hidden><div className="absolute inset-x-0 top-1/2 h-0.5 -translate-y-1/2 bg-primary/60" /></div>
                    <div className="grid gap-2 sm:grid-cols-3">{bottom.map((c) => <Bone key={c} cat={c} causes={value[c] ?? []} onChange={(x) => set(c, x)} readOnly={readOnly} />)}</div>
                </div>
                <div className="flex items-center gap-2 md:max-w-56">
                    <ArrowRight className="hidden h-6 w-6 shrink-0 text-primary md:block" aria-hidden />
                    <div className="w-full rounded-md border-2 border-primary bg-primary/5 p-3 text-sm font-medium">{problem || t('qnc.rca.problem_here')}</div>
                </div>
            </div>
            <figcaption className="text-xs text-muted-foreground">{t('qnc.rca.ishikawa_help')}</figcaption>
        </figure>
    );
}
