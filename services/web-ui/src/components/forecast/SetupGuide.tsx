import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { StatusBadge } from '@/components/ui/status-badge';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import type { StatusTone } from '@/lib/status';
import { setupProgress, type SetupStep, type StepState } from '@/hooks/useForecastSetup';

const TONE: Record<StepState, StatusTone> = { done: 'good', todo: 'warning', wait: 'info', optional: 'neutral' };

/** What forecasts already have to work with, and what to set up next, each with a way to do it. */
export function SetupGuide({ steps, onTab }: { steps: SetupStep[]; onTab: (tab: string) => void }) {
    const { t } = useTranslation();
    const [busy, setBusy] = useState<string | null>(null);
    if (steps.length === 0) return null;
    const { done, total } = setupProgress(steps);
    const run = async (s: SetupStep) => {
        if (s.action?.tab) { onTab(s.action.tab); return; }
        setBusy(s.key);
        try { await s.action?.run?.(); } catch (e) { showApiError(e, t('forecast.failed')); } finally { setBusy(null); }
    };
    return (
        <Section title={t('forecast.setup_title')} description={t('forecast.setup_intro')}
            actions={<span className="text-sm text-muted-foreground">{t('forecast.setup_progress', { done, total })}</span>}>
            <ul className="divide-y rounded-lg border bg-card">
                {steps.map(s => (
                    <li key={s.key} className="grid gap-x-6 gap-y-2 px-4 py-3 text-sm sm:grid-cols-[7rem_minmax(0,1fr)_auto] sm:items-center">
                        <StatusBadge tone={TONE[s.state]} className="justify-self-start">{t(`forecast.setup_state_${s.state}`)}</StatusBadge>
                        <div className="min-w-0">
                            <p className="font-medium">{s.title}</p>
                            <p className="max-w-prose text-muted-foreground">{s.detail}</p>
                        </div>
                        {s.action && (s.action.to
                            ? <Button asChild variant="outline" size="sm" className="justify-self-start"><Link to={s.action.to}>{s.action.label}</Link></Button>
                            : <Button variant="outline" size="sm" className="justify-self-start" disabled={busy === s.key} onClick={() => void run(s)}>{s.action.label}</Button>)}
                    </li>
                ))}
            </ul>
        </Section>
    );
}
