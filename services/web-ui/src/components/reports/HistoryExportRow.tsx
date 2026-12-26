import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { TagChips } from '@/components/history/TagChips';
import { TagsDialog } from '@/components/history/TagsDialog';
import { useTagList } from '@/components/history/useTagList';
import { Download } from '@/components/icons';
import { ExportDialog } from '@/components/trend/ExportDialog';
import { Button } from '@/components/ui/button';
import { MAX_EXPORT_TAGS } from '@/lib/historyExport';
import { rememberedHistory } from '@/lib/historyView';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { ExportRow } from './ExportRow';

/** The history of some tags as a file: which tags here, how in the dialog. */
export function HistoryExportRow({ span, tz }: { span: { from: number; to: number }; tz: string }) {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { tags, error } = useTagList();
    // Those looked at on the history page are a likely start.
    const [ids, setIds] = useState(() => (orgId === null ? [] : rememberedHistory(orgId)?.tags ?? []));
    const [open, setOpen] = useState<'tags' | 'export' | null>(null);
    const chosen = ids.flatMap((id) => tags?.find((x) => x.id === id) ?? []);
    // The remembered ones get their names with the list of the tags.
    const waiting = ids.length > 0 && !tags && !error;
    const close = () => setOpen(null);
    return (
        <ExportRow title={t('reportsPage.history_title')} description={t('reportsPage.history_desc')} action={waiting || chosen.length > 0
            ? <Button className="md:min-w-44 max-md:justify-self-start" disabled={waiting} onClick={() => setOpen('export')}><Download size={16} aria-hidden /> {t('reportsPage.history_export', { count: waiting ? ids.length : chosen.length })}</Button>
            : <Button className="md:min-w-44 max-md:justify-self-start" onClick={() => setOpen('tags')}>{t('historyTools.choose.open')}</Button>}>
            {waiting && <div className="h-8 max-sm:h-11" aria-hidden />}
            {chosen.length > 0 && (
                <TagChips tags={chosen} removeLabel={(name) => t('historyTools.choose.remove', { name })} onRemove={(id) => setIds(ids.filter((x) => x !== id))}>
                    <Button variant="ghost" size="sm" onClick={() => setOpen('tags')}>{t('historyTools.choose.change')}</Button>
                </TagChips>
            )}
            <TagsDialog open={open === 'tags'} onOpenChange={close} chosen={chosen.map((x) => x.id)} onChoose={setIds} max={MAX_EXPORT_TAGS} />
            {open === 'export' && <ExportDialog open onOpenChange={close} tags={chosen} period={{ start: span.from, end: span.to }} tz={tz} />}
        </ExportRow>
    );
}
