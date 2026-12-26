import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import { Check } from '@/components/icons';
import { cn } from '@/lib/utils';

/** Choice, preview, result: where the operation is. */
export function EngineeringSteps({ step }: { step: 0 | 1 | 2 }) {
    const { t } = useTranslation();
    const steps = [t('engineering.step.source'), t('engineering.step.preview'), t('engineering.step.report')];
    return (
        <ol className="flex items-center gap-2 text-sm" aria-label={t('engineering.step.label')}>
            {steps.map((label, i) => (
                <Fragment key={label}>
                    {i > 0 && <li aria-hidden className={cn('h-px w-4 sm:w-10', i <= step ? 'bg-primary' : 'bg-border')} />}
                    <li aria-current={i === step ? 'step' : undefined} className="flex items-center gap-2">
                        <span className={cn('grid size-6 shrink-0 place-items-center rounded-full border text-xs font-medium',
                            i < step && 'border-primary text-primary',
                            i === step && 'border-primary bg-primary text-primary-foreground',
                            i > step && 'text-muted-foreground')}>
                            {i < step ? <Check size={16} aria-hidden /> : i + 1}
                        </span>
                        <span className={i === step ? 'font-semibold' : 'text-muted-foreground'}>{label}</span>
                    </li>
                </Fragment>
            ))}
        </ol>
    );
}
