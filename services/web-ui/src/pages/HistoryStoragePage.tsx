import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router-dom';
import type { StorageAnswer, TagStorage } from '@/api/history';
import { Database } from '@/components/icons';
import { BulkStorageDialog } from '@/components/storage/BulkStorageDialog';
import { LOOKS, nextSort, pickRows, type Look, type StorageSort } from '@/components/storage/storageList';
import { StorageCards } from '@/components/storage/StorageCards';
import { StorageTable } from '@/components/storage/StorageTable';
import { TagStorageDialog } from '@/components/storage/TagStorageDialog';
import { useStorageList } from '@/components/storage/useStorage';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu, DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { usePhone } from '@/hooks/usePhone';
import { usePlantZone } from '@/hooks/usePlantZone';
import { useUrlSearch } from '@/hooks/useUrlSearch';
import { formatNumber } from '@/lib/historyFormat';
import { estimateSpace, formatBytes, timeWords } from '@/lib/storageSettings';
import { useAuthStore } from '@/stores/useAuthStore';

const PAGE_ROWS = 50;

/** Which tags are stored, when, and how much that makes. */
export default function HistoryStoragePage() {
    const { t } = useTranslation();
    const list = useStorageList();
    return (
        <div className="space-y-6">
            <PageHeader title={t('historyStorage.page.title')} description={t('historyStorage.page.subtitle')} />
            {list.data ? <Storage answer={list.data} now={list.dataUpdatedAt} />
                : list.error ? <ErrorState title={t('historyStorage.page.failed')} error={list.error} onRetry={() => void list.refetch()} />
                    : <PageSkeleton rows={8} />}
        </div>
    );
}

function Figures({ answer }: { answer: StorageAnswer }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const ofAll = useAuthStore((s) => s.isGlobalAdmin());
    const space = estimateSpace(answer.readings_24h, answer.retention_days);
    const n = (v: number) => formatNumber(v, 0, lang);
    const longest = answer.default_max_interval_s;
    return (
        <div className="space-y-2">
            <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                <KpiTile label={t('historyStorage.page.kpi_stored')} value={n(answer.historized)} unit={t('historyStorage.page.of', { n: n(answer.total) })} />
                <KpiTile label={t('historyStorage.page.kpi_readings')} value={n(answer.readings_24h)} help={t('historyStorage.page.kpi_readings_help')} />
                <KpiTile label={t('historyStorage.page.kpi_day')} value={formatBytes(space.day, lang)} help={t('historyStorage.page.kpi_day_help')} />
                <KpiTile label={t(space.forever ? 'historyStorage.page.kpi_year' : 'historyStorage.page.kpi_kept', { days: n(space.days) })} value={formatBytes(space.kept, lang)}
                    help={t('historyStorage.page.kpi_kept_help')} />
                <KpiTile className="max-md:col-span-2" label={t('historyStorage.page.kpi_retention')}
                    value={space.forever ? t('historyStorage.page.forever') : t('historyStorage.page.days', { count: space.days, n: n(space.days) })} />
            </KpiGrid>
            <p className="text-sm text-muted-foreground">
                {longest > 0 ? t('historyStorage.page.installation', { time: timeWords(longest * 1000, lang, t) }) : t('historyStorage.page.installation_never')}
                {ofAll && <> <Link to="/settings/system/database" className="text-primary hover:underline">{t('historyStorage.page.to_settings')}</Link></>}
            </p>
        </div>
    );
}

function Storage({ answer, now }: { answer: StorageAnswer; now: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const tz = usePlantZone();
    const phone = usePhone();
    const mayChange = useAuthStore((s) => s.user?.role === 'admin');
    const [address, setAddress] = useSearchParams();
    const [q, setQ] = useUrlSearch();
    const asked = address.get('show');
    const look = LOOKS.find((l) => l === asked) ?? null;
    const [path, setPath] = useState('');
    const [sort, setSort] = useState<StorageSort>({ by: 'place', down: false });
    const [picked, setPicked] = useState<ReadonlySet<number>>(new Set());
    const [open, setOpen] = useState<TagStorage | null>(null);
    const [changing, setChanging] = useState(false);
    const defaultMaxS = answer.default_max_interval_s;

    const paths = useMemo(() => [...new Set(answer.tags.map((x) => x.path))], [answer.tags]);
    const { rows, counts } = useMemo(() => pickRows(answer.tags, { q, look, path, sort }, now, defaultMaxS, lang), [answer.tags, q, look, path, sort, now, defaultMaxS, lang]);
    const pager = usePagination(rows, PAGE_ROWS);
    const columns = useColumnVisibility('history-storage', [
        { id: 'name', label: t('historyStorage.page.col_tag'), locked: true },
        { id: 'mode', label: t('historyStorage.page.col_mode') },
        { id: 'deadband', label: t('historyStorage.page.col_deadband') },
        { id: 'least', label: t('historyStorage.page.col_least') },
        { id: 'most', label: t('historyStorage.page.col_most') },
        { id: 'line', label: t('historyStorage.page.col_line') },
        { id: 'readings', label: t('historyStorage.page.col_readings') },
        { id: 'last', label: t('historyStorage.page.col_last') },
    ]);
    // Those picked that are still there; a filter does not take them out of the choice.
    const chosen = useMemo(() => answer.tags.filter((x) => picked.has(x.id)), [answer.tags, picked]);

    const show = (l: Look | null) => {
        pager.setPage(0);
        setAddress((a) => {
            const next = new URLSearchParams(a);
            if (l) next.set('show', l);
            else next.delete('show');
            return next;
        }, { replace: true });
    };
    const pick = (ids: number[], on: boolean) => setPicked((p) => {
        const next = new Set(p);
        for (const id of ids) {
            if (on) next.add(id);
            else next.delete(id);
        }
        return next;
    });

    if (answer.total === 0) {
        return <EmptyState icon={Database} title={t('historyStorage.page.empty')} description={t('historyStorage.page.empty_text')}
            action={<Button asChild variant="outline"><Link to="/tags">{t('historyStorage.page.to_tags')}</Link></Button>} />;
    }
    return (
        <>
            <Figures answer={answer} />
            <div className="space-y-3">
                <Toolbar>
                    <SearchInput value={q} onValueChange={(v) => { setQ(v); pager.setPage(0); }} placeholder={t('historyStorage.page.search')} />
                    {paths.length > 1 && (
                        <NativeSelect value={path} onChange={(e) => { setPath(e.target.value); pager.setPage(0); }} aria-label={t('historyStorage.page.where')} className="sm:max-w-72 max-sm:w-full">
                            <option value="">{t('historyStorage.page.everywhere')}</option>
                            {paths.map((p) => <option key={p} value={p}>{p}</option>)}
                        </NativeSelect>
                    )}
                    {LOOKS.map((l) => (
                        <FilterChip key={l} pressed={look === l} onPressedChange={(on) => show(on ? l : null)} count={counts[l]}>{t(`historyStorage.page.look_${l}`)}</FilterChip>
                    ))}
                    {!phone && <div className="ml-auto"><ColumnVisibilityMenu {...columns} /></div>}
                </Toolbar>
                {look && <p className="text-sm text-muted-foreground">{t(`historyStorage.page.about_${look}`)}</p>}
                {mayChange && chosen.length > 0 && (
                    <div className="sticky top-0 z-20 flex flex-wrap items-center gap-2 rounded-md border border-primary/40 bg-card px-3 py-2 text-sm" role="status">
                        <span className="font-medium">{t('historyStorage.page.picked', { count: chosen.length })}</span>
                        {rows.length > pager.visible.length && !rows.every((r) => picked.has(r.id)) && (
                            <Button variant="ghost" size="sm" onClick={() => pick(rows.map((r) => r.id), true)}>{t('historyStorage.page.pick_found', { count: rows.length })}</Button>
                        )}
                        <Button variant="ghost" size="sm" onClick={() => setPicked(new Set())}>{t('historyStorage.page.pick_none')}</Button>
                        <Button className="ml-auto" onClick={() => setChanging(true)}>{t('historyStorage.page.change')}</Button>
                    </div>
                )}
                {rows.length === 0
                    ? <p className="rounded-lg border bg-card px-4 py-10 text-center text-sm text-muted-foreground">{t('historyStorage.page.none_found')}</p>
                    : phone ? (
                        <StorageCards rows={pager.visible} now={now} defaultMaxS={defaultMaxS} picked={mayChange ? picked : undefined} onPick={pick} onOpen={setOpen} />
                    ) : (
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <StorageTable rows={pager.visible} now={now} tz={tz} defaultMaxS={defaultMaxS} show={columns.isVisible} sort={sort}
                                onSort={(by) => { setSort((s) => nextSort(s, by)); pager.setPage(0); }} picked={mayChange ? picked : undefined} onPick={pick} onOpen={setOpen} />
                        </div>
                    )}
                <DataTablePagination {...pager} />
            </div>
            {open && (
                <TagStorageDialog key={open.id} tag={open} defaultMaxS={defaultMaxS} retentionDays={answer.retention_days} mayChange={mayChange} onClose={() => setOpen(null)} />
            )}
            {changing && chosen.length > 0 && (
                <BulkStorageDialog tags={chosen} defaultMaxS={defaultMaxS} onClose={() => setChanging(false)}
                    onSaved={() => { setChanging(false); setPicked(new Set()); }} />
            )}
        </>
    );
}
