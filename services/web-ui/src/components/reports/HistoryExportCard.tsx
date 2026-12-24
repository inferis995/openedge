import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { TagChips } from '@/components/history/TagChips';
import { TagsDialog } from '@/components/history/TagsDialog';
import { useTagList } from '@/components/history/useTagList';
import { ExportDialog } from '@/components/trend/ExportDialog';
import { Button } from '@/components/ui/button';
import { Card, CardDescription, CardTitle } from '@/components/ui/card';
import { MAX_EXPORT_TAGS } from '@/lib/historyExport';
import { rememberedHistory } from '@/lib/historyView';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The history of some tags as a file: which tags here, how in the dialog. */
export function HistoryExportCard({ span, tz }: { span: { from: number; to: number }; tz: string }) {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { tags } = useTagList();
    // Those looked at on the history page are a likely start.
    const [ids, setIds] = useState(() => (orgId === null ? [] : rememberedHistory(orgId)?.tags ?? []));
    const [open, setOpen] = useState<'tags' | 'export' | null>(null);
    const chosen = ids.flatMap((id) => tags?.find((x) => x.id === id) ?? []);
    const close = () => setOpen(null);
    return (
        <Card className="grid gap-3 p-4">
            <div className="space-y-1">
                <CardTitle>{t('reportsPage.history_title')}</CardTitle>
                <CardDescription>{t('reportsPage.history_desc')}</CardDescription>
            </div>
            {chosen.length > 0 && (
                <TagChips tags={chosen} removeLabel={(name) => t('historyTools.choose.remove', { name })} onRemove={(id) => setIds(ids.filter((x) => x !== id))}>
                    <Button variant="ghost" size="sm" onClick={() => setOpen('tags')}>{t('historyTools.choose.change')}</Button>
                </TagChips>
            )}
            <div>
                {chosen.length > 0
                    ? <Button onClick={() => setOpen('export')}>{t('reportsPage.history_export', { count: chosen.length })}</Button>
                    : <Button onClick={() => setOpen('tags')}>{t('historyTools.choose.open')}</Button>}
            </div>
            <TagsDialog open={open === 'tags'} onOpenChange={close} chosen={chosen.map((x) => x.id)} onChoose={setIds} max={MAX_EXPORT_TAGS} />
            {open === 'export' && <ExportDialog open onOpenChange={close} tags={chosen} period={{ start: span.from, end: span.to }} tz={tz} />}
        </Card>
    );
}
