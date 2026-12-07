import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { tagsApi } from '@/api/tags';
import { showApiError } from '@/lib/api-error-handler';
import i18n from '@/i18n';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

export interface WriteTarget {
    id: number;
    alias: string;
    dataType: string;
    currentValue: unknown;
    /** A BACnet point: the command stays in its priority array until released. */
    bacnet?: boolean;
}

/** Writes one value to the PLC, typed by the tag's data type. */
export function TagWriteDialog({ target, onClose }: { target: WriteTarget | null; onClose: () => void }) {
    const { t: tr } = useTranslation();
    const writeDialogTag = target;
    const setWriteDialogTag = (v: null) => { if (v === null) onClose(); };
    // The value proposed: the opposite of a boolean, else the current value.
    const [writeValue, setWriteValue] = useState<string>(() => target
        ? (target.dataType === 'BOOL'
            ? (target.currentValue === true ? 'false' : 'true')
            : (target.currentValue != null ? String(target.currentValue) : '0'))
        : '');
    const [writeLoading, setWriteLoading] = useState(false);

    const handleTagWrite = async () => {
        if (!writeDialogTag) return;
        setWriteLoading(true);
        try {
            let value: number | string | boolean = writeValue;
            if (writeDialogTag.dataType === 'BOOL') {
                value = writeValue === 'true';
            } else if (writeDialogTag.dataType === 'INT' || writeDialogTag.dataType === 'UINT' || writeDialogTag.dataType === 'DINT') {
                value = parseInt(writeValue, 10);
            } else if (writeDialogTag.dataType === 'REAL') {
                value = parseFloat(writeValue);
            }
            // parseInt("abc") is NaN, and NaN went to the PLC.
            if (typeof value === 'number' && Number.isNaN(value)) {
                toast.warning(i18n.t('tags.write_not_a_number', { type: writeDialogTag.dataType }));
                return;
            }
            await tagsApi.writeTag(writeDialogTag.id, { value });
            toast.success(i18n.t('tags.write_sent'));
            setWriteDialogTag(null);
        } catch (err) {
            // The write used to fail with nothing on screen: the operator saw
            // the dialog stay open and could not tell why.
            showApiError(err, i18n.t('tags.write_failed'));
        } finally {
            setWriteLoading(false);
        }
    };

    // A BACnet command stays in the point's priority array until released.
    const handleTagRelease = async () => {
        if (!writeDialogTag) return;
        setWriteLoading(true);
        try {
            await tagsApi.releaseTag(writeDialogTag.id);
            toast.success(i18n.t('tagsPage.release_sent'));
            setWriteDialogTag(null);
        } catch (err) {
            showApiError(err, i18n.t('tags.write_failed'));
        } finally {
            setWriteLoading(false);
        }
    };

    return (
        <Dialog open={!!writeDialogTag} onOpenChange={(open) => !open && setWriteDialogTag(null)}>
            <DialogContent className="sm:max-w-md">
                <DialogHeader>
                    <DialogTitle>{tr('tagsPage.write_title', { alias: writeDialogTag?.alias })}</DialogTitle>
                    <DialogDescription>
                        {tr('tagsPage.write_desc')}
                    </DialogDescription>
                </DialogHeader>
                <div className="space-y-4 py-2">
                    <div className="flex items-center gap-2">
                        <span className="text-sm text-muted-foreground">{tr('tagsPage.write_type')}</span>
                        <Badge variant="secondary">{writeDialogTag?.dataType}</Badge>
                    </div>
                    {writeDialogTag?.dataType === 'BOOL' ? (
                        <Select value={writeValue} onValueChange={setWriteValue}>
                            <SelectTrigger>
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="true">TRUE</SelectItem>
                                <SelectItem value="false">FALSE</SelectItem>
                            </SelectContent>
                        </Select>
                    ) : (
                        <Input
                            type={writeDialogTag?.dataType === 'REAL' ? 'number' : 'text'}
                            step={writeDialogTag?.dataType === 'REAL' ? '0.01' : undefined}
                            value={writeValue}
                            onChange={(e) => setWriteValue(e.target.value)}
                            placeholder={tr('tagsPage.write_placeholder')}
                            className="font-mono"
                        />
                    )}
                </div>
                {writeDialogTag?.bacnet && (
                    <p className="text-xs text-muted-foreground">{tr('tagsPage.bacnet_command_hint')}</p>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={() => setWriteDialogTag(null)}>{tr('common.cancel')}</Button>
                    {writeDialogTag?.bacnet && (
                        <Button variant="outline" onClick={handleTagRelease} disabled={writeLoading}>
                            {tr('tagsPage.release')}
                        </Button>
                    )}
                    <Button onClick={handleTagWrite} disabled={writeLoading}>
                        {writeLoading ? tr('tagsPage.writing') : tr('tagsPage.write')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
