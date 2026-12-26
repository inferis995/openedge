import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { SavedTrendView } from '@/api/trendViews';
import { Check, Download, HelpCircle, Link2, Maximize2, MessageSquarePlus, Minimize2, Printer, Image as Picture, SlidersHorizontal, Trend, Undo } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { IconButton } from '@/components/ui/icon-button';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { useCanExport } from '@/hooks/useCanExport';
import { useChartTheme } from '@/hooks/useChartTheme';
import { useOrgModules } from '@/hooks/useOrgModules';
import { usePhone } from '@/hooks/usePhone';
import { useTrendData } from '@/hooks/useTrendData';
import { limitLines, onChart, useLimits, useTrendMarks } from '@/hooks/useTrendMarks';
import { useSettled, useTrendStats } from '@/hooks/useTrendStats';
import { namedPens, useTrendTags } from '@/hooks/useTrendTags';
import { useTrendView } from '@/hooks/useTrendView';
import { copyText } from '@/lib/copyText';
import { serverNow } from '@/lib/serverClock';
import { isState } from '@/lib/trendData';
import { formatInstant, formatValue, formatWindow, zoneOf } from '@/lib/trendFormat';
import { followsNow, resolvePeriod, ROLLING, toWall, type RollingPreset } from '@/lib/trendPeriod';
import { zoomed } from '@/lib/trendState';
import { around, decodeView, encodeView, MAX_PENS } from '@/lib/trendView';
import { cn } from '@/lib/utils';
import { AnalysisPanel } from './AnalysisPanel';
import { BottomPanel, Divider } from './BottomPanel';
import { ChartHelp } from './ChartHelp';
import { ChartNotices } from './ChartNotices';
import { useSpan } from './readingsThere';
import { within } from './chart/gestures';
import { colorOf, type ChartPen, type ChartSpec } from './chart/scene';
import { TrendChart } from './chart/TrendChart';
import type { Mark, Measure } from './chart/types';
import { EventsPanel } from './EventsPanel';
import { ExportDialog } from './ExportDialog';
import { LiveFeed } from './LiveFeed';
import { NoteDialog, type NoteDraft } from './NoteDialog';
import { ComparedWith, Incomplete, NotStored } from './OverChart';
import type { PenTableProps } from './PenTable';
import { ReadingsTable } from './ReadingsTable';
import { SavedViews } from './SavedViews';
import { TAG_DRAG, TagPicker } from './TagPicker';
import { HandTools, LiveSwitch, PeriodTools } from './TrendToolbar';
import { useChartBox, useCoarse, useFullscreen, useKept, useWide } from './useChartBox';
import { useForecasts } from './useForecasts';
import { usePicture } from './usePicture';
import { useRoom } from './useRoom';
import { ViewOptions } from './ViewOptions';

/** The panel under the chart is as high as what is in it, until somebody moves its edge. */
const AS_NEEDED = -1;
/** Under a finger, on a panel as wide as a desk's screen. */
const TOUCH = 'pointer-coarse:[&>button]:h-11 pointer-coarse:[&>button]:min-w-11';
const NO_MEASURE: Measure = { a: null, b: null };

/** The trend of one organization, for one user: with another of either it begins again. */
export function TrendWorkspace({ orgId, userId, orgZone }: { orgId: number; userId: number | undefined; orgZone: string | undefined }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const { state, dispatch, mine, query } = useTrendView(orgId, userId);
    const { own } = state, keep = () => dispatch({ type: 'keep' });
    const { view } = state;
    const theme = useChartTheme();
    const phone = usePhone(), wide = useWide(), coarse = useCoarse();
    const canExport = useCanExport();
    const modules = useOrgModules(orgId);
    const forecasting = modules === null || modules.has('forecast');

    const root = useRef<HTMLDivElement>(null);
    const [full, toggleFull] = useFullscreen();
    const room = useRoom(root, 560, `${own}`);
    const { ref: chartBox, points, scene, onScene } = useChartBox();
    const [picker, setPicker] = useKept('openedge.trend.tags', !view.pens.length);
    const [panel, setPanel] = useKept('openedge.trend.panel', AS_NEEDED);
    const [sheet, setSheet] = useState<'tags' | 'options' | null>(null);
    const [exporting, setExporting] = useState(false);
    const [help, setHelp] = useState(false);
    const [note, setNote] = useState<NoteDraft | null>(null);
    const [hand, setHand] = useState(false);
    const [measure, setMeasure] = useState<Measure>(NO_MEASURE);
    const [highlighted, setHighlighted] = useState<number | null>(null);
    const [opened, setOpened] = useState<SavedTrendView | null>(null);

    // ── Data ────────────────────────────────────────────────────────────────
    const listed = useTrendTags(orgId);
    const asked = useMemo(() => view.pens.map(p => ({ id: p.id, line: p.line })), [view.pens]);
    const ids = useMemo(() => view.pens.map(p => p.id), [view.pens]);
    const [ahead, setAhead] = useState(0);
    const data = useTrendData({ orgId, pens: asked, period: view.period, live: view.live, compare: view.compare, points, tz: orgZone, ahead });
    const { stage, answer } = data;
    const tz = data.tz ?? orgZone ?? 'UTC';

    const curves = useMemo(() => (answer?.series ?? []).filter(s => !isState(s) && ids.includes(s.id)).map(s => s.id), [answer, ids]);
    const forecasts = useForecasts(stage, orgId, curves, view.forecast && forecasting, answer);
    const until = forecasts.end;
    // A third of what is on screen at most: the past is what is looked at.
    const future = answer && followsNow(view.period) && until > answer.now ? Math.min(until - answer.now, (answer.end - answer.start) / 2) : 0;
    const further = Math.round(future / 60_000) * 60_000;
    if (further !== ahead) setAhead(further);

    const { missing } = data;
    useEffect(() => {
        if (!missing.length) return;
        dispatch({ type: 'remove', ids: missing });
        toast.warning(t('trendPage.pens_gone', { count: missing.length }));
    }, [missing, dispatch, t]);

    // ── What is drawn ───────────────────────────────────────────────────────
    const allLimits = view.show.includes('limits');
    const limited = useMemo(() => view.pens.filter(p => (p.limits || allLimits) && curves.includes(p.id)).map(p => p.id), [view.pens, allLimits, curves]);
    const rules = useLimits(orgId, limited);
    const pens = useMemo<ChartPen[]>(() => namedPens(view.pens, data.tags, listed.byId).map(p => {
        const lines = limitLines(rules.get(p.id) ?? [], v => formatValue(v, p.tag.decimals, lang));
        return { ...p, limits: p.limits || allLimits, lines };
    }), [view.pens, data.tags, listed.byId, rules, allLimits, lang]);
    const spec = useMemo<ChartSpec>(() => ({
        pens, layout: view.layout, scales: view.scales, highlighted: ids.includes(highlighted ?? 0) ? highlighted : null, tz, lang, theme,
        words: { yes: t('trendPage.state_yes'), no: t('trendPage.state_no'), none: t('trendPage.no_data'), doubtful: t('trendPage.doubtful'), hatched: t('trendPage.hatched') },
    }), [pens, view.layout, view.scales, highlighted, ids, tz, lang, theme, t]);

    const names = useCallback((id: number) => pens.find(p => p.id === id)?.label ?? `#${id}`, [pens]);
    const paths = useCallback((id: number) => data.tags.get(id)?.path ?? listed.byId.get(id)?.path ?? '', [data.tags, listed.byId]);
    const gateways = useMemo(() => [...new Set(ids.flatMap(id => listed.byId.get(id)?.gatewayId ?? []))], [ids, listed.byId]);
    const events = useTrendMarks({ orgId, ids, gateways, answer, show: view.show, listed: view.tab === 'events', names });
    const { marks: happened } = events;
    const marks = useMemo(() => onChart(happened, view.show), [happened, view.show]);
    const markRows = (['alarm', 'outage', 'note'] as const).filter(k => marks.some(m => m.kind === k));

    const shown = answer && { from: answer.start, to: answer.end };
    // What the figures are of. Until its curves are here, not the window they still show.
    const figured = !('preset' in view.period) ? view.period : data.settled ? shown : undefined;
    const stats = useTrendStats(orgId, asked, figured ?? null, 'window');
    const looked = figured ?? shown;
    const { under, settled } = data, compared = settled && !!data.other?.settled;
    const other = useMemo(() => (compared && under && answer ? { from: Math.round(under(answer.start)), to: Math.round(under(answer.end)) } : null), [compared, under, answer]);
    const otherStats = useTrendStats(orgId, asked, other, 'other');
    const between = useTrendStats(orgId, asked, useSettled(measure.a, measure.b), 'between', false);
    const span = useSpan(orgId, ids);

    // ── What is done ────────────────────────────────────────────────────────
    const nowWindow = () => ({ ...stage.window });
    const look = useCallback((w: { from: number; to: number }) => dispatch({ type: 'look', ...within(w, Math.max(serverNow(), until)) }), [dispatch, until]);
    const zoom = (factor: number, at?: number) => {
        const w = nowWindow();
        // Followed live it stays live, with the next period there is.
        if (view.live && at === undefined) {
            const rolling = Object.entries(ROLLING) as [RollingPreset, number][], now = w.to - w.from - ahead;
            const next = factor < 1 ? rolling.filter(([, s]) => s < now * 0.99).pop() : rolling.find(([, s]) => s > now * 1.01);
            if (next) { dispatch({ type: 'period', period: { preset: next[0] } }); return; }
        }
        look(zoomed(w, factor, at));
    };
    const step = (by: -1 | 1) => dispatch({ type: 'step', by, window: { from: stage.window.from, to: stage.window.to - (view.live ? ahead : 0) }, now: serverNow(), tz });
    const go = (at: number) => {
        const s = stage.window.to - stage.window.from;
        look({ from: at - s * 0.8, to: at + s * 0.2 });
    };
    const goMark = (m: Mark) => { if (m.note?.editable) setNote({ note: m.note, start: m.from, end: m.to, tagId: m.note.tag_id }); else look(around(m.from, m.to ?? (m.open ? null : m.from), serverNow())); };
    /** Of the stretch measured, of the instant looked at, of now, or somewhere on screen: the dialog has the time to change. */
    const newNote = (at?: number) => {
        const { a, b } = measure, w = stage.window, now = serverNow();
        const two = at === undefined && a !== null && b !== null && a !== b;
        const one = at ?? a ?? b ?? stage.cursor?.at ?? (now <= w.to ? now : (w.from + w.to) / 2);
        setNote({ start: Math.round(two ? Math.min(a, b) : one), end: two ? Math.max(a, b) : null, tagId: spec.highlighted });
    };
    const toggleMeasure = () => {
        const w = stage.window, third = (Math.min(w.to, serverNow()) - w.from) / 3;
        setMeasure(measure.a !== null || measure.b !== null ? NO_MEASURE : { a: Math.round(w.from + third), b: Math.round(w.from + 2 * third) });
    };
    const add = (more: number[]) => {
        const fresh = more.filter(id => !ids.includes(id));
        if (ids.length + fresh.length > MAX_PENS) toast.warning(t('trendPage.pens_limit', { max: MAX_PENS }));
        dispatch({ type: 'add', ids: fresh });
    };
    const drop = (e: DragEvent) => {
        const dragged = e.dataTransfer.getData(TAG_DRAG);
        if (!dragged) return;
        e.preventDefault();
        add(dragged.split(',').map(Number).filter(n => Number.isSafeInteger(n) && n > 0));
    };
    const changePen: PenTableProps['onPen'] = (id, change) => {
        if (change.limits === false && allLimits) {
            // They were on for all: now for all the others.
            for (const p of view.pens) if (p.id !== id) dispatch({ type: 'pen', id: p.id, change: { limits: true } });
            dispatch({ type: 'layer', layer: 'limits', on: false });
        }
        dispatch({ type: 'pen', id, change });
    };
    const share = async () => {
        // Live it stays live. Standing still, whoever opens it sees these instants, and not their own last hour or yesterday.
        const still = view.live ? query : encodeView({ ...view, period: { from: Math.round(stage.window.from), to: Math.round(stage.window.to) } });
        const ok = await copyText(`${window.location.origin}${window.location.pathname}?${still}`);
        if (ok) toast.success(t('trendPage.link_copied')); else toast.error(t('trendPage.link_failed'));
    };
    const picture = usePicture({ spec, stage, marks, stats: stats.exact, title: opened?.name ?? t('trendPage.title'), paths });

    // ── The page ────────────────────────────────────────────────────────────
    const empty = !view.pens.length;
    const colors = pens.map(p => ({ id: p.id, color: colorOf(theme, p.slot) }));
    const period = figured ?? resolvePeriod(view.period, serverNow(), tz);
    const visible = pens.filter(p => !p.hidden);
    const label = t('trendPage.chart_label', { period: formatWindow(period.from, period.to, tz, lang), pens: visible.map(p => p.label).join(', ') });
    const today = (() => { const w = toWall(serverNow(), tz); return `${w.year}-${String(w.month).padStart(2, '0')}-${String(w.day).padStart(2, '0')}`; })();
    const options = (
        <ViewOptions view={view} dispatch={dispatch} today={today} forecast={forecasting} allLimits={allLimits} onAllLimits={on => dispatch({ type: 'layer', layer: 'limits', on })}
            forecastNote={forecasts.settled ? (forecasts.found ? t('trendPage.forecast_hint') : t('trendPage.forecast_none')) : undefined} />
    );
    const tagPicker = (className?: string) => (
        <TagPicker orgId={orgId} tags={listed.tags} loading={listed.isLoading} error={listed.error} onRetry={() => void listed.refetch()} chosen={ids}
            onAdd={add} onRemove={id => dispatch({ type: 'remove', ids: [id] })} className={className} />
    );
    const showTags = () => (wide ? setPicker(!picker) : setSheet('tags'));
    const hands = (
        <HandTools canBack={state.back.length > 0} canForward={state.forward.length > 0} hand={hand} measuring={measure.a !== null || measure.b !== null}
            dispatch={dispatch} onZoom={zoom} onHand={() => setHand(!hand)} onMeasure={toggleMeasure} />
    );
    const periodTools = (
        <PeriodTools period={view.period} tz={tz} since={span.data?.first} dispatch={dispatch} onStep={step} atNow={view.live || stage.window.to >= serverNow() - 1000} />
    );
    const liveSwitch = <LiveSwitch live={view.live} connected={data.connected} onLive={() => dispatch({ type: 'live', on: !view.live, window: nowWindow() })} />;
    const savedViews = (
        <SavedViews orgId={orgId} query={query} opened={opened} onOpened={setOpened}
            onOpen={v => {
                const next = decodeView(new URLSearchParams(v.query));
                if (!next) return;
                dispatch({ type: 'open', view: next, own: true });
                // Written as the page writes it: one saved by hand, or by the command line, is not changed for that.
                setOpened({ ...v, query: encodeView(next) });
            }} />
    );
    const more = (
        <MoreActions actions={[
            phone && !own && !!mine && { id: 'mine', label: t('trendPage.my_view_long'), icon: Undo, onSelect: mine },
            phone && !own && { id: 'keep', label: t('trendPage.keep_view_long'), icon: Check, onSelect: keep },
            phone && canExport && { id: 'export', label: t('trendPage.export'), icon: Download, onSelect: () => setExporting(true), disabled: empty },
            { id: 'link', label: t('trendPage.copy_link'), icon: Link2, onSelect: () => void share(), disabled: empty },
            { id: 'note', label: t('trendPage.note_add'), icon: MessageSquarePlus, onSelect: () => newNote(), disabled: empty },
            { id: 'png', label: t('trendPage.save_picture'), icon: Picture, onSelect: () => void picture.save(), disabled: empty || !settled },
            { id: 'print', label: t('trendPage.print'), icon: Printer, onSelect: () => void picture.print(), disabled: empty || !settled },
            !phone && { id: 'help', label: t('trendPage.help'), icon: HelpCircle, onSelect: () => setHelp(true) },
        ]} />
    );
    const table: PenTableProps = {
        stage, spec, tags: data.tags, paths, stats: stats.stats, statsError: !!(stats.error ?? data.error), otherStats: otherStats.stats, measure, between: between.stats, betweenError: !!between.error, scales: scene,
        onPen: changePen, onScale: (key, mode) => dispatch({ type: 'scale', key, mode }), onRemove: id => dispatch({ type: 'remove', ids: [id] }),
        onMove: (id, to) => dispatch({ type: 'move', id, to }), onHighlight: setHighlighted,
    };
    const row = coarse ? 53 : view.compare === 'off' ? 41 : 48;
    const needed = view.tab === 'pens' ? 84 + row * Math.min(5, pens.length) + (measure.a !== null || measure.b !== null ? 41 : 0) : 330;
    const panelHeight = Math.min(panel === AS_NEEDED ? needed : panel, Math.max(0, (full ? window.innerHeight : room) - 330));

    return (
        <div ref={root} style={phone ? undefined : { height: full ? '100dvh' : room }}
            className={cn('flex flex-col gap-3', full && 'fixed inset-0 z-40 overflow-auto bg-background p-3')}>
            {view.live && !empty && <LiveFeed orgId={orgId} ids={ids} feed={data.feed} />}
            {phone ? (
                // The bar of the app has the title already: the chart is what the screen is for.
                <>
                    <h1 className="sr-only">{t('trendPage.title')}</h1>
                    {periodTools}
                    <div className="flex items-center gap-2 [&>button]:h-11 [&>button]:min-w-11">
                        {liveSwitch}
                        <Button variant="outline" onClick={showTags} className="h-11 flex-1">{t('trendPage.tags')}</Button>
                        <IconButton variant="outline" icon={SlidersHorizontal} label={t('trendPage.options')} className="size-11" onClick={() => setSheet('options')} />
                        {savedViews}
                        {more}
                    </div>
                </>
            ) : (
                <>
                    <PageHeader className="shrink-0 items-center" title={t('trendPage.title')}
                        actions={(
                            <div className={cn('flex flex-wrap items-center gap-2', TOUCH)}>
                                {savedViews}
                                {canExport && <Button variant="outline" disabled={empty} onClick={() => setExporting(true)}><Download size={16} />{t('trendPage.export')}</Button>}
                                {more}
                                <IconButton variant="outline" icon={full ? Minimize2 : Maximize2} label={t(full ? 'trendPage.full_off' : 'trendPage.full_on')} onClick={toggleFull} />
                            </div>
                        )}>
                        {!own && (
                            <p className="flex flex-wrap items-center gap-x-3 text-sm text-muted-foreground">
                                {t('trendPage.from_link')}
                                {mine && <button type="button" className="font-medium text-primary underline-offset-4 hover:underline" onClick={mine}>{t('trendPage.my_view')}</button>}
                                <button type="button" className="font-medium text-primary underline-offset-4 hover:underline" onClick={keep}>{t('trendPage.keep_view')}</button>
                            </p>
                        )}
                    </PageHeader>
                    <div className={cn('flex shrink-0 flex-wrap items-center gap-2', TOUCH)}>
                        {periodTools}
                        {liveSwitch}
                        {hands}
                        <span className="ml-auto" />
                        <Button variant="outline" aria-pressed={wide ? picker : undefined} onClick={showTags}>{t('trendPage.tags')}</Button>
                        <Popover>
                            <PopoverTrigger asChild><Button variant="outline">{t('trendPage.options')}</Button></PopoverTrigger>
                            <PopoverContent align="end" className="max-h-[var(--radix-popover-content-available-height)] w-96 overflow-y-auto">{options}</PopoverContent>
                        </Popover>
                    </div>
                </>
            )}

            <div className="flex min-h-0 flex-1 gap-3">
                {wide && picker && <aside aria-label={t('trendPage.tags')} className="flex w-80 shrink-0 flex-col overflow-hidden rounded-lg border bg-card">{tagPicker('flex-1')}</aside>}
                <section className="flex min-w-0 flex-1 flex-col overflow-hidden rounded-lg border bg-card max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0"
                    onDragOver={e => { if (e.dataTransfer.types.includes(TAG_DRAG)) e.preventDefault(); }} onDrop={drop}>
                    {empty ? (
                        <div className="flex flex-1 items-center justify-center p-6">
                            <EmptyState icon={Trend} title={t('trendPage.empty_title')} description={t(wide && picker ? 'trendPage.empty_text_beside' : 'trendPage.empty_text')}
                                action={wide && picker ? undefined : <Button onClick={showTags}>{t('trendPage.choose_tags')}</Button>} />
                        </div>
                    ) : (
                        <>
                            <NotStored names={pens.filter(p => data.tags.get(p.id)?.historize === false).map(p => p.label)} />
                            <ComparedWith other={data.other} ids={visible.map(p => p.id)} tz={tz} onOff={() => dispatch({ type: 'compare', mode: 'off' })} />
                            {!data.error && !!events.error && view.tab !== 'events' && <Incomplete what="marks" onRetry={events.retry} />}
                            {!data.error && !!stats.error && <Incomplete what="figures" onRetry={stats.refetch} />}
                            <div ref={chartBox} className={cn('flex min-h-0 flex-col', phone ? 'h-[58dvh] min-h-80' : 'flex-1')}>
                                <TrendChart className="flex-1" stage={stage} spec={spec} label={label} marks={marks} markRows={markRows} onMark={goMark} measure={measure} onMeasure={setMeasure}
                                    hand={hand} until={until} onLook={look} onBack={() => dispatch({ type: 'back' })} onStep={step} onZoom={zoom} onNote={newNote} onScene={onScene}>
                                    <ChartNotices orgId={orgId} stage={stage} ids={visible.map(p => p.id)} answer={answer} error={data.error} loading={data.loading} settled={settled} fetching={data.fetching}
                                        offline={view.live && !data.connected} tz={tz} onRetry={data.refetch} onGo={go} />
                                    {!visible.length && <p className="absolute inset-0 flex items-center justify-center text-sm text-muted-foreground">{t('trendPage.all_hidden')}</p>}
                                </TrendChart>
                            </div>
                            {phone && <div className="flex justify-center border-t py-0.5">{hands}</div>}
                            {!phone && <Divider height={panelHeight} max={Math.max(0, room - 330)} onHeight={setPanel} onReset={() => setPanel(AS_NEEDED)} />}
                            <div className="flex flex-col overflow-hidden" style={phone ? undefined : { height: panelHeight }}>
                                <BottomPanel tab={view.tab} onTab={tab => dispatch({ type: 'tab', tab })} measure={measure} onMeasure={setMeasure} onLook={look} table={table} phone={phone} tz={tz}
                                    analysis={v => (looked ? (
                                        <AnalysisPanel pens={colors} period={looked} tz={tz} view={v} onViewChange={tab => dispatch({ type: 'tab', tab })}
                                            xy={view.xy} onXyChange={xy => dispatch({ type: 'xy', xy })} onInstant={go} />
                                    ) : null)}
                                    readings={() => (looked ? <ReadingsTable pens={colors} period={looked} tz={tz} onInstant={go} /> : null)}
                                    events={() => (
                                        <EventsPanel marks={happened} now={serverNow()} tz={tz} loading={events.loading} error={events.error} tooMany={events.tooMany}
                                            onRetry={events.retry} onAdd={() => newNote()}
                                            onGo={m => look(around(m.from, m.to ?? (m.open ? null : m.from), serverNow()))} onNote={goMark} />
                                    )} />
                            </div>
                        </>
                    )}
                </section>
            </div>

            <Dialog open={sheet !== null} onOpenChange={o => { if (!o) setSheet(null); }}>
                {/* On a phone the keyboard would cover the list before it is seen. */}
                <DialogContent className={cn('focus-visible:outline-none', sheet === 'tags' && 'h-[85dvh] grid-rows-[auto_minmax(0,1fr)] gap-0 overflow-hidden p-0 max-sm:p-0!')}
                    onOpenAutoFocus={e => { if (phone) { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); } }}>
                    <DialogHeader className={cn(sheet === 'tags' && 'px-3 pt-4')}>
                        <DialogTitle>{t(sheet === 'tags' ? 'trendPage.tags' : 'trendPage.options')}</DialogTitle>
                        <DialogDescription className="sr-only">{t(sheet === 'tags' ? 'trendPage.empty_text' : 'trendPage.options')}</DialogDescription>
                    </DialogHeader>
                    {sheet === 'tags' ? tagPicker() : options}
                </DialogContent>
            </Dialog>
            {exporting && looked && (
                <ExportDialog open onOpenChange={setExporting} period={{ start: looked.from, end: looked.to }} tz={tz} tags={answer?.series.filter(s => ids.includes(s.id)) ?? []} />
            )}
            {help && <ChartHelp onClose={() => setHelp(false)} />}
            {note && <NoteDialog draft={note} tz={tz} pens={pens} onClose={() => setNote(null)} onSaved={events.renewNotes} />}
            <p className="sr-only" role="status">{answer ? t('trendPage.updated', { time: formatInstant(answer.now, tz, lang, 'minute'), zone: zoneOf(answer.now, tz, lang) }) : ''}</p>
        </div>
    );
}
