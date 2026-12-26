import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
    Bell, BellRing, CalendarClock, ChevronRight, ClipboardList, Package, Pencil, Plus, Trash2, Wrench, Zap,
    type IconType,
} from '@/components/icons';
import { outlookApi, type Coming, type ComingSource, type Question } from '@/api/outlook';
import type { RiskLikelihood } from '@/api/forecast';
import { AskDialog } from '@/components/forecast/AskDialog';
import { OutlookAnswer, TrustBadge } from '@/components/forecast/OutlookAnswer';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Section } from '@/components/verticals/kit';
import { StatusBadge } from '@/components/ui/status-badge';
import { useNow } from '@/hooks/useNow';
import { showApiError } from '@/lib/api-error-handler';
import { RowActions } from '@/components/table/RowActions';
import { RISK_TONE } from '@/lib/forecastUi';
import { BUCKETS, amount, askText, bucketOf, dayText, inWords, money, outlookKeys, rangeText, tell, type Draft } from '@/lib/outlookUi';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

const ICON: Record<ComingSource, IconType> = {
    question: CalendarClock, alarm: Bell, maintenance: Wrench, part: Package, order: ClipboardList, energy: Zap,
};

/**
 * What is coming, in dates and amounts: the questions people asked, then what
 * the plant's own data says by itself — alarms ahead, maintenance due, parts
 * running out, orders finishing, energy at the end of the month.
 */
export function UpcomingSection() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const now = useNow(60_000);
    // Opened from a tag's page: ?ask=reach&tag=12.
    const [dialog, setDialog] = useState<{ start?: Partial<Draft>; edit?: Question } | null>(() => {
        const ask = params.get('ask');
        const tag = Number(params.get('tag')) || undefined;
        return ask ? { start: { tagId: tag, kind: ask === 'total' ? 'total' : ask === 'reach' ? 'reach' : undefined } } : null;
    });
    const close = () => {
        setDialog(null);
        if (params.has('ask')) setParams(p => { p.delete('ask'); p.delete('tag'); return p; }, { replace: true });
    };

    const questions = useQuery({ queryKey: outlookKeys.questions(selectedOrgId), queryFn: outlookApi.questions, refetchInterval: 60_000 });
    const upcoming = useQuery({ queryKey: outlookKeys.upcoming(selectedOrgId), queryFn: outlookApi.upcoming, refetchInterval: 60_000 });
    const byThemselves = (upcoming.data ?? []).filter(c => c.source !== 'question');
    const energy = byThemselves.filter(c => c.source === 'energy');
    const dated = byThemselves.filter(c => c.source !== 'energy');
    const failed = questions.error && !questions.data ? questions : upcoming.error && !upcoming.data ? upcoming : undefined;

    return (
        <div className="space-y-8">
            <Section title={t('outlook.questions_title')} description={t('outlook.questions_intro')}
                actions={<Button onClick={() => setDialog({})}><Plus size={16} />{t('outlook.ask')}</Button>}>
                {failed && <ErrorState title={t('forecast.failed')} error={failed.error} onRetry={() => void failed.refetch()} />}
                {questions.isLoading && <PageSkeleton variant="cards" rows={1} />}
                {questions.data?.length === 0 && <Examples onPick={start => setDialog({ start })} />}
                {!!questions.data?.length && (
                    <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                        {questions.data.map(q => <QuestionCard key={q.id} q={q} now={now} onEdit={() => setDialog({ edit: q })} />)}
                    </div>
                )}
            </Section>

            {upcoming.data && (
                <Section title={t('outlook.auto_title')} description={t('outlook.auto_intro')}>
                    {dated.length === 0 && <Card><EmptyState icon={CalendarClock} title={t('outlook.auto_empty')} description={t('outlook.auto_empty_hint')} /></Card>}
                    {BUCKETS.map(b => {
                        const list = dated.filter(c => bucketOf(c.due, now) === b);
                        return list.length > 0 && (
                            <div key={b}>
                                <h3 className="mb-1.5 text-sm font-medium text-muted-foreground">{t(`outlook.bucket_${b}`)}</h3>
                                <ul className="divide-y rounded-lg border bg-card">
                                    {list.map(c => <ComingRow key={`${c.source}:${c.ref_id}:${c.tag_id ?? ''}`} c={c} now={now} />)}
                                </ul>
                            </div>
                        );
                    })}
                </Section>
            )}

            {energy.length > 0 && (
                <Section title={t('outlook.energy_title')} description={t('outlook.energy_intro')}>
                    <ul className="divide-y rounded-lg border bg-card">
                        {energy.map(c => <EnergyRow key={c.ref_id} c={c} now={now} />)}
                    </ul>
                </Section>
            )}

            {dialog && <AskDialog key={dialog.edit?.id ?? 'new'} start={dialog.start} edit={dialog.edit} onClose={close} />}
        </div>
    );
}

const EXAMPLES: { key: string; start: Partial<Draft> }[] = [
    { key: 'empty', start: { kind: 'reach' } },
    { key: 'service', start: { kind: 'reach' } },
    { key: 'month', start: { kind: 'total', period: 'month' } },
];

/** Nothing asked yet: what sort of questions there are. */
function Examples({ onPick }: { onPick: (start: Partial<Draft>) => void }) {
    const { t } = useTranslation();
    return (
        <Card className="grid divide-y overflow-hidden md:grid-cols-3 md:divide-x md:divide-y-0">
            {EXAMPLES.map(({ key, start }) => (
                <button key={key} type="button" onClick={() => onPick(start)}
                    className="flex items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/50 focus-visible:-outline-offset-2">
                    <span className="min-w-0 flex-1 space-y-1">
                        <span className="block text-sm font-medium">{t(`outlook.example_${key}`)}</span>
                        <span className="block text-xs text-muted-foreground">{t(`outlook.example_${key}_hint`)}</span>
                    </span>
                    <ChevronRight size={16} className="mt-0.5 shrink-0 text-muted-foreground" aria-hidden />
                </button>
            ))}
        </Card>
    );
}

function QuestionCard({ q, now, onEdit }: { q: Question; now: number; onEdit: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { user, isAdmin } = useAuthStore();
    const [removing, setRemoving] = useState(false);
    const mine = isAdmin() || (!!user && q.created_by === user.id);
    const words = askText(q, t, i18n.language);
    const remove = async () => {
        try {
            await outlookApi.remove(q.id);
            await Promise.all([qc.invalidateQueries({ queryKey: ['forecast-questions'] }), qc.invalidateQueries({ queryKey: ['forecast-upcoming'] })]);
            toast.success(t('outlook.removed'));
        } catch (e) {
            showApiError(e, t('forecast.failed'));
        }
    };
    return (
        <article className="flex min-w-0 flex-col gap-3 rounded-lg border bg-card p-4">
            <header className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                    <h3 className="text-sm font-medium">{q.name || words}</h3>
                    <p className="truncate text-xs text-muted-foreground">{[q.name && words, q.place].filter(Boolean).join(', ')}</p>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                    {q.notify && <span title={t('outlook.notifying')} className="p-1 text-muted-foreground"><BellRing className="size-4" /><span className="sr-only">{t('outlook.notifying')}</span></span>}
                    {mine && <RowActions label={t('outlook.actions', { name: q.name || words })} actions={[
                        { id: 'edit', label: t('outlook.edit'), icon: Pencil, onSelect: onEdit },
                        { id: 'remove', label: t('outlook.remove'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => setRemoving(true) },
                    ]} />}
                </div>
            </header>
            {q.answer
                ? <OutlookAnswer kind={q.kind} answer={q.answer} unit={q.unit} now={now} compact />
                : <p className="text-sm text-muted-foreground">{t('forecast.desc_pending')}</p>}
            <ConfirmDialog open={removing} title={t('outlook.remove_q', { name: q.name || words })} destructive onConfirm={() => void remove()} onCancel={() => setRemoving(false)} />
        </article>
    );
}

const linkOf = (c: Coming): string => ({
    question: '/forecasts', alarm: `/trend?pens=${c.tag_id}&range=24h&live=1&fc=1`, maintenance: '/cmms/assets', part: '/cmms/parts',
    order: `/production-orders/${c.ref_id}`, energy: '/energy',
}[c.source]);

const fact = (c: Coming, key: string) => (typeof c.facts?.[key] === 'number' ? c.facts[key] as number : undefined);

/** One thing on its way: what, when, and what the date rests on. */
function ComingRow({ c, now }: { c: Coming; now: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const Icon = ICON[c.source];
    const n = (v?: number) => amount(v, c.unit, lang);
    const range = rangeText({ p10: c.earliest, p90: c.latest }, t, lang, now);
    const likelihood = c.facts?.likelihood as RiskLikelihood | undefined;
    const late = fact(c, 'late_hours');
    const title = {
        question: c.title, maintenance: t('outlook.row_maintenance', { title: c.title, subject: c.subject }),
        part: t('outlook.row_part', { title: c.title }), order: t('outlook.row_order', { title: c.title, subject: c.subject }), energy: c.title,
        alarm: c.title || t(`forecast.limit_${c.facts?.type as string}`),
    }[c.source];
    const detail = {
        question: '', energy: '',
        alarm: [c.subject, c.place, fact(c, 'threshold') !== undefined && `${t(`forecast.limit_${c.facts?.type as string}`)} ${n(fact(c, 'threshold'))}`],
        maintenance: [fact(c, 'remaining') !== undefined && t('outlook.row_left', { value: n(fact(c, 'remaining')) }), c.answer?.per_day && t('outlook.row_pace', { value: n(c.answer.per_day) })],
        part: [t('outlook.row_stock', { stock: n(fact(c, 'stock')), min: n(fact(c, 'min_stock')) }), t('outlook.row_withdrawals', { count: fact(c, 'withdrawals') ?? 0 })],
        order: [t('outlook.row_progress', { good: n(fact(c, 'good')), quantity: n(fact(c, 'quantity')) }),
            c.answer?.reason === 'paused' ? t('outlook.row_paused') : c.facts?.basis === 'pace' && t('outlook.row_from_pace')],
    }[c.source];
    return (
        <li>
            <Link to={linkOf(c)} className="flex flex-col gap-2 p-3 transition-colors hover:bg-muted/50 sm:flex-row sm:items-center sm:gap-4 sm:px-4">
                <span className="flex min-w-0 flex-1 items-start gap-3">
                    <Icon className={cn('mt-0.5 size-4 shrink-0 text-muted-foreground', c.attention && 'text-status-warning')} />
                    <span className="min-w-0">
                        <span className="block text-sm font-medium">{title}</span>
                        <span className="block text-xs text-muted-foreground">{(Array.isArray(detail) ? detail : [detail]).filter(Boolean).join(', ')}</span>
                    </span>
                </span>
                <span className="flex flex-wrap items-center gap-1.5 pl-7 sm:pl-0">
                    {late !== undefined && late >= 1 && <StatusBadge tone="warning">{t('outlook.row_late', { value: lateText(late, lang) })}</StatusBadge>}
                    {late !== undefined && late <= -1 && <StatusBadge tone="good">{t('outlook.row_in_time')}</StatusBadge>}
                    {likelihood && <StatusBadge tone={RISK_TONE[likelihood]}>{t(`forecast.risk_${likelihood}`)}</StatusBadge>}
                    <TrustBadge trust={c.trust} />
                </span>
                <span className="pl-7 sm:w-52 sm:pl-0 sm:text-right">
                    <span className="block text-sm font-medium">{c.state === 'unlikely' && c.source !== 'alarm' ? t('outlook.unlikely') : c.due ? inWords(c.due, lang, now) : t('outlook.not_expected')}</span>
                    <span className="block text-xs text-muted-foreground">{range || (c.due && dayText(c.due, lang, now))}</span>
                </span>
                <ChevronRight className="hidden size-4 shrink-0 text-muted-foreground sm:block" />
            </Link>
        </li>
    );
}

const lateText = (hours: number, lang: string) => (hours < 48
    ? new Intl.NumberFormat(lang, { style: 'unit', unit: 'hour', unitDisplay: 'long', maximumFractionDigits: 0 }).format(hours)
    : new Intl.NumberFormat(lang, { style: 'unit', unit: 'day', unitDisplay: 'long', maximumFractionDigits: 0 }).format(hours / 24));

/** A main meter at the end of the month: quantity, and what it will cost. */
function EnergyRow({ c, now }: { c: Coming; now: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    if (!c.answer) return null;
    const told = tell('total', c.answer, c.unit ?? '', t, lang, now);
    const cost = c.facts?.cost as { q50?: number } | undefined;
    const currency = typeof c.facts?.currency === 'string' ? c.facts.currency : 'EUR';
    return (
        <li>
            <Link to={linkOf(c)} className="flex flex-col gap-2 p-3 transition-colors hover:bg-muted/50 sm:flex-row sm:items-center sm:gap-4 sm:px-4">
                <span className="min-w-0 flex-1">
                    <span className="block text-sm font-medium">{[c.title, c.subject].filter(Boolean).join(', ')}</span>
                    {told.details.map(d => <span key={d} className="block text-xs text-muted-foreground">{d}</span>)}
                </span>
                <TrustBadge trust={c.trust} />
                <span className="sm:w-52 sm:text-right">
                    <span className="block text-lg font-semibold tabular-nums">{told.headline}</span>
                    {cost?.q50 !== undefined && <span className="block text-xs text-muted-foreground">{t('outlook.about_cost', { value: money(cost.q50, currency, lang) })}</span>}
                </span>
                <ChevronRight className="hidden size-4 shrink-0 text-muted-foreground sm:block" />
            </Link>
        </li>
    );
}
