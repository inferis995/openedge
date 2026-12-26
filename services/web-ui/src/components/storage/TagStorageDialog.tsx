import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { toast } from 'sonner';
import type { TagStorage } from '@/api/history';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FormError } from '@/components/ui/field';
import { formatApiError } from '@/lib/api-error-handler';
import { changesOf, storageErrors, type StorageValue } from '@/lib/storageSettings';
import { StorageFields } from './StorageFields';
import { useSaveStorage } from './useStorage';

/** How one tag is stored: to look at, and for who may, to change. */
export function TagStorageDialog({ tag, defaultMaxS, retentionDays, mayChange, onClose }: {
    tag: TagStorage;
    defaultMaxS: number;
    retentionDays: number;
    mayChange: boolean;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const [value, setValue] = useState<StorageValue>({
        historize: tag.historize, mode: tag.mode, deadband: tag.deadband, min_interval_ms: tag.min_interval_ms, max_interval_s: tag.max_interval_s, trend_line: tag.trend_line,
    });
    const save = useSaveStorage();
    // Of a tag that is not stored the other settings are out of sight: they stay as they are.
    const draft = changesOf(tag, value.historize ? value : { historize: false });
    const changed = Object.keys(draft).length > 0;
    const wrong = value.historize && Object.keys(storageErrors(value)).length > 0;
    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-w-2xl focus-visible:outline-none" onOpenAutoFocus={(e) => { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); }}>
                <DialogHeader>
                    <DialogTitle className="break-words">{t('historyStorage.page.one_title', { name: tag.name })}</DialogTitle>
                    <DialogDescription>{tag.path}, <span className="font-mono">{tag.code}</span></DialogDescription>
                </DialogHeader>
                {!mayChange && <p className="text-sm text-muted-foreground">{t('historyStorage.page.read_only')}</p>}
                <StorageFields value={value} onChange={setValue} tag={tag} now={tag} defaultMaxS={defaultMaxS} retentionDays={retentionDays} disabled={!mayChange || save.isPending} />
                <FormError>{save.error && formatApiError(save.error).message}</FormError>
                <DialogFooter className="sm:items-center">
                    {tag.last_at !== null && (
                        <Button asChild variant="ghost" className="sm:mr-auto">
                            <Link to={`/trend?pens=${tag.id}&range=24h`}>{t('historyStorage.page.see_trend')}</Link>
                        </Button>
                    )}
                    <Button variant="outline" onClick={onClose}>{t(mayChange ? 'common.cancel' : 'common.close')}</Button>
                    {mayChange && (
                        <Button disabled={!changed || wrong || save.isPending}
                            onClick={() => save.mutate({ tags: [tag], draft }, {
                                onSuccess: () => {
                                    toast.success(t('historyStorage.page.saved', { count: 1 }));
                                    onClose();
                                },
                            })}>
                            {t(save.isPending ? 'historyStorage.page.saving' : 'historyStorage.page.save')}
                        </Button>
                    )}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
