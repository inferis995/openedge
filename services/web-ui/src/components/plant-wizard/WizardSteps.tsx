import { useTranslation } from 'react-i18next';
import { Check } from '@/components/icons';
import { cn } from '@/lib/utils';

export interface WizardStep {
    id: string;
    label: string;
    /** What was chosen in it, once it is done: the site's name, the gateway's. */
    chosen?: string;
}

/**
 * Where the wizard is, and what has been set so far: a column beside the form,
 * one line and a bar on a phone.
 */
export function WizardSteps({ steps, current }: { steps: WizardStep[]; current: number }) {
    const { t } = useTranslation();
    return (
        <>
            <div className="md:hidden">
                <p className="text-sm">
                    <span className="font-semibold">{steps[current].label}</span>
                    <span className="text-muted-foreground">, {t('plantWizard.step_of', { n: current + 1, total: steps.length })}</span>
                </p>
                <div className="mt-2 grid gap-1" style={{ gridTemplateColumns: `repeat(${steps.length}, 1fr)` }} aria-hidden>
                    {steps.map((s, i) => <span key={s.id} className={cn('h-1 rounded-sm', i <= current ? 'bg-primary' : 'bg-border')} />)}
                </div>
            </div>
            <ol className="hidden md:block" aria-label={t('plantWizard.progress')}>
                {steps.map((s, i) => (
                    <li key={s.id} aria-current={i === current ? 'step' : undefined} className="relative flex gap-3 pb-5 last:pb-0">
                        {i < steps.length - 1 && <span aria-hidden className={cn('absolute left-3 top-6 h-full w-px', i < current ? 'bg-primary' : 'bg-border')} />}
                        <span className={cn('z-10 grid size-6 shrink-0 place-items-center rounded-full border text-xs font-medium',
                            i < current && 'border-primary bg-card text-primary',
                            i === current && 'border-primary bg-primary text-primary-foreground',
                            i > current && 'bg-card text-muted-foreground')}>
                            {i < current ? <Check size={16} aria-hidden /> : i + 1}
                        </span>
                        <span className="min-w-0 pt-0.5">
                            <span className={cn('block text-sm', i === current ? 'font-semibold' : i > current && 'text-muted-foreground')}>{s.label}</span>
                            {i < current && s.chosen && <span className="block truncate text-xs text-muted-foreground" title={s.chosen}>{s.chosen}</span>}
                        </span>
                    </li>
                ))}
            </ol>
        </>
    );
}
