import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { toast } from 'sonner';
import { tagsApi, type TagRevision } from '@/api/tags';
import { RotateCcw } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ErrorState } from '@/components/ui/page-state';
import i18n from '@/i18n';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import type { Tag } from '@/types';
import { fieldName, fieldText } from '../tagFields';

const when = (at: string) => new Date(at).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' });

/** What comes with a forced value and says nothing by itself. */
const ASIDE = new Set(['forced_by', 'forced_at']);

/** Who changed the tag, when and what, with a way back to how it was. */
export function TagRevisions({ tag, onRestored }: { tag: Tag; onRestored: (t: Tag) => void }) {
    const { t } = useTranslation();
    const { data, isPending, error, refetch } = useQuery({ queryKey: ['tags', 'revisions', tag.id, tag.rev], queryFn: () => tagsApi.revisions(tag.id) });
    if (error) return <ErrorState title={t('tagChanges.failed')} error={error} onRetry={() => void refetch()} />;
    if (isPending) return <p className="py-6 text-sm text-muted-foreground" role="status">{t('tagChanges.loading')}</p>;
    if (data.length === 0) return <p className="py-6 text-sm text-muted-foreground">{t('tagChanges.none')}</p>;

    const restore = async (r: TagRevision) => {
        if (!(await confirmAction({ title: t('tagChanges.restore_title'), description: t('tagChanges.restore_text', { date: when(r.at) }), confirmLabel: t('tagChanges.restore') }))) return;
        try {
            onRestored(await tagsApi.restore(tag.id, r.rev));
            toast.success(t('tagChanges.restored'));
        } catch (err) {
            showApiError(err);
        }
    };
    const grid = 'grid grid-cols-3 gap-x-4 gap-y-1';
    return (
        <ol className="divide-y">
            {data.map((r, i) => {
                const changes = (r.changes ?? []).filter((c) => !ASIDE.has(c.field));
                return (
                    <li key={r.rev} className="space-y-2 py-3 first:pt-0">
                        <div className="flex min-h-8 items-center justify-between gap-4">
                            <p className="text-sm">
                                <span className="font-semibold">{when(r.at)}</span>
                                <span className="block text-xs text-muted-foreground">
                                    {t(`tagChanges.${r.action}`)}, {r.username || t('tagChanges.somebody')}
                                    {r.source && i18n.exists(`tagChanges.source.${r.source}`) && ` ${t(`tagChanges.source.${r.source}`)}`}
                                </span>
                            </p>
                            {i === 0
                                ? <span className="shrink-0 text-xs text-muted-foreground">{t('tagChanges.current')}</span>
                                : <Button type="button" variant="outline" size="sm" onClick={() => void restore(r)}><RotateCcw size={16} aria-hidden /> {t('tagChanges.restore')}</Button>}
                        </div>
                        {changes.length > 0 && (
                            <div role="table" className="rounded-md border text-sm">
                                <div role="row" className={`${grid} rounded-t-md bg-muted/70 px-3 py-1.5 text-xs font-semibold text-muted-foreground`}>
                                    {(['field', 'before', 'after'] as const).map((c) => <span key={c} role="columnheader">{t(`tagChanges.${c}`)}</span>)}
                                </div>
                                {changes.map((c) => (
                                    <div key={c.field} role="row" className={`${grid} border-t px-3 py-1.5`}>
                                        <span role="cell" className="text-muted-foreground">{fieldName(t, c.field)}</span>
                                        <span role="cell" className="wrap-anywhere">{fieldText(t, c.field, c.old, tag.eu_unit)}</span>
                                        <span role="cell" className="font-medium wrap-anywhere">{fieldText(t, c.field, c.new, tag.eu_unit)}</span>
                                    </div>
                                ))}
                            </div>
                        )}
                    </li>
                );
            })}
        </ol>
    );
}
