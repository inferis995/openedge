import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus, X } from '@/components/icons';
import { SIX_M, type SixM, type Why } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

// The two root cause tools of D4: the 5 Whys, a chain of questions each
// asking why of the answer before, and the Ishikawa (fishbone) diagram, the
// causes sorted into the 6M with the problem at the head.

/** The 5 Whys: each step's question starts from the answer above. */
export function FiveWhys({ value, onChange, readOnly }: { value: Why[]; onChange: (w: Why[]) => void; readOnly?: boolean }) {
    const { t } = useTranslation();
    const steps = value.length ? value : [{ question: '', answer: '' }];
    const set = (i: number, patch: Partial<Why>) => onChange(steps.map((w, j) => (j === i ? { ...w, ...patch } : w)));
    if (readOnly) {
        return (
            <ol className="divide-y text-sm">
                {value.map((w, i) => (
                    <li key={i} className="flex gap-3 py-1.5">
                        <span className="w-4 shrink-0 text-muted-foreground">{i + 1}</span>
                        <span className="min-w-0"><span className="block text-muted-foreground">{w.question}</span>{w.answer}</span>
                    </li>
                ))}
            </ol>
        );
    }
    return (
        <div className="space-y-2">
            <ol className="space-y-2">
                {steps.map((w, i) => (
                    <li key={i} className="grid grid-cols-[1rem_minmax(0,1fr)_2.25rem] items-start gap-2 md:grid-cols-[1rem_minmax(0,1fr)_minmax(0,1fr)_2.25rem]">
                        <span className="pt-2 text-sm text-muted-foreground max-sm:pt-3" aria-hidden>{i + 1}</span>
                        <Input aria-label={t('qnc.rca.why_n', { n: i + 1 })} value={w.question}
                            placeholder={i === 0 ? t('qnc.rca.first_why') : t('qnc.rca.next_why', { answer: steps[i - 1].answer || '…' })}
                            onChange={(e) => set(i, { question: e.target.value })} />
                        <Input aria-label={t('qnc.rca.because_n', { n: i + 1 })} value={w.answer} placeholder={t('qnc.rca.because')}
                            className="max-md:col-start-2 max-md:row-start-2" onChange={(e) => set(i, { answer: e.target.value })} />
                        {steps.length > 1 && (
                            <IconButton icon={X} label={t('qnc.rca.remove_step', { n: i + 1 })} className="max-md:col-start-3 max-md:row-start-1"
                                onClick={() => onChange(steps.filter((_, j) => j !== i))} />
                        )}
                    </li>
                ))}
            </ol>
            {steps.length < 7 && (
                <Button type="button" variant="outline" size="sm"
                    onClick={() => onChange([...steps, { question: steps[steps.length - 1].answer ? t('qnc.rca.why_q', { answer: steps[steps.length - 1].answer }) : '', answer: '' }])}>
                    <Plus className="size-4" aria-hidden />{t('qnc.rca.add_why')}
                </Button>
            )}
        </div>
    );
}

function Bone({ cat, causes, onChange, readOnly, below }: {
    cat: SixM; causes: string[]; onChange: (c: string[]) => void; readOnly?: boolean;
    /** Under the spine: the bone leans the other way. */
    below?: boolean;
}) {
    const { t } = useTranslation();
    const [text, setText] = useState('');
    const add = () => { if (text.trim()) { onChange([...causes, text.trim()]); setText(''); } };
    return (
        <div className={cn('relative min-w-0 space-y-1.5 md:py-2 md:pl-8', below ? 'md:pt-3' : 'md:pb-3')}>
            <span aria-hidden className={cn('absolute inset-y-0 left-0 hidden w-px bg-input md:block', below ? 'origin-bottom -skew-x-6' : 'origin-top skew-x-6')} />
            <p className="text-sm font-medium">{t(`qnc.six_m.${cat}`)}</p>
            {causes.length > 0 ? (
                <ul className="space-y-0.5">
                    {causes.map((c, i) => (
                        <li key={i} className="flex items-start justify-between gap-1 text-sm">
                            <span className="min-w-0 break-words py-0.5">{c}</span>
                            {!readOnly && (
                                <button type="button" className="grid size-7 shrink-0 place-items-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground max-sm:size-11" aria-label={t('qnc.rca.remove_cause', { cause: c })}
                                    onClick={() => onChange(causes.filter((_, j) => j !== i))}><X className="size-4" aria-hidden /></button>
                            )}
                        </li>
                    ))}
                </ul>
            ) : readOnly && <p className="text-sm text-muted-foreground">–</p>}
            {!readOnly && (
                <form className="flex gap-1" onSubmit={(e) => { e.preventDefault(); add(); }}>
                    <Input value={text} aria-label={t('qnc.rca.add_cause_to', { cat: t(`qnc.six_m.${cat}`) })}
                        placeholder={t('qnc.rca.add_cause')} onChange={(e) => setText(e.target.value)} />
                    <IconButton type="submit" variant="outline" icon={Plus} label={t('qnc.rca.add_cause')} disabled={!text.trim()} />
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
    const bones = (list: SixM[], below?: boolean) => (
        <div className="grid gap-x-3 gap-y-4 md:grid-cols-3">
            {list.map((c) => <Bone key={c} cat={c} causes={value[c] ?? []} onChange={(x) => set(c, x)} readOnly={readOnly} below={below} />)}
        </div>
    );
    return (
        <figure aria-label={t('qnc.rca.ishikawa')} className="grid items-center gap-y-4 md:grid-cols-[minmax(0,1fr)_10rem]">
            <div className="max-md:order-last">
                {bones(top)}
                <div className="hidden h-0.5 bg-foreground md:block" aria-hidden />
                <div className="max-md:mt-4">{bones(bottom, true)}</div>
            </div>
            <figcaption className="border-l-4 border-foreground py-1 pl-3 text-sm font-medium">{problem || t('qnc.rca.problem_here')}</figcaption>
        </figure>
    );
}
