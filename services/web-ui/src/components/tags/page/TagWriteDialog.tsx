import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { tagsApi } from '@/api/tags';
import { showApiError } from '@/lib/api-error-handler';
import i18n from '@/i18n';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import type { Tag } from '@/types';
import { WithUnit } from './WithUnit';
import { formatTagValue } from './tagRows';

export interface WriteTarget {
    id: number;
    alias: string;
    dataType: string;
    currentValue: unknown;
    tag: Tag;
    /** A BACnet point: the command stays in its priority array until released. */
    bacnet?: boolean;
}

/**
 * The value as the PLC holds it, in as few digits as say it: confirming the
 * dialog unchanged must write the same number. 71.28872680664062, a REAL, is
 * 71.28873; nothing is rounded to decimals, or 0.0034 would be written as 0.
 */
function exact(v: unknown): string {
    if (typeof v !== 'number' || Number.isInteger(v) || Math.fround(v) !== v) return String(v);
    for (const digits of [6, 7, 8, 9]) {
        const short = Number(v.toPrecision(digits));
        if (Math.fround(short) === v) return String(short);
    }
    return String(v);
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
            : (target.currentValue != null ? exact(target.currentValue) : '0'))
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

    if (!writeDialogTag) return null;
    const { tag, dataType, currentValue, bacnet } = writeDialogTag;
    return (
        <Dialog open onOpenChange={(open) => !open && setWriteDialogTag(null)}>
            <DialogContent className="outline-none sm:max-w-md" onOpenAutoFocus={(e) => {
                // On the first of two choices the focus would look like the choice.
                if (dataType !== 'BOOL') return;
                e.preventDefault();
                (e.currentTarget as HTMLElement).focus();
            }}>
                <DialogHeader>
                    <DialogTitle>{tr('tagsPage.write_title', { alias: writeDialogTag.alias || tag.code })}</DialogTitle>
                    <DialogDescription>{tr('tagsPage.write_desc')}</DialogDescription>
                </DialogHeader>
                <form className="contents" onSubmit={(e) => { e.preventDefault(); void handleTagWrite(); }}>
                    <DetailList>
                        <DetailItem label={tr('tagsPage.col_address')}><span className="font-mono text-xs">{tag.code}</span></DetailItem>
                        <DetailItem label={tr('tagsPage.write_current')}>
                            <span className="text-lg font-semibold leading-tight">{typeof currentValue === 'number'
                                ? Number(exact(currentValue)).toLocaleString(i18n.language, { maximumFractionDigits: 20 })
                                : formatTagValue(tag, { value: currentValue, timestamp: 0, quality: 0 })}</span>
                            {tag.eu_unit && currentValue != null && <span className="ml-1 font-normal text-muted-foreground">{tag.eu_unit}</span>}
                        </DetailItem>
                    </DetailList>
                    <Field label={tr('tagsPage.write_new')} htmlFor="tag-write-value" hint={dataType === 'BOOL' ? undefined : tr('tagsPage.write_type', { type: dataType })}>
                        {dataType === 'BOOL' ? (
                            <Segmented label={tr('tagsPage.write_new')} value={writeValue} onValueChange={setWriteValue} className="w-full"
                                options={[{ value: 'true', label: 'On' }, { value: 'false', label: 'Off' }]} />
                        ) : (
                            <WithUnit unit={tag.eu_unit}>
                                <Input id="tag-write-value"
                                    type={dataType === 'REAL' ? 'number' : 'text'}
                                    step={dataType === 'REAL' ? 'any' : undefined}
                                    value={writeValue}
                                    onChange={(e) => setWriteValue(e.target.value)}
                                    placeholder={tr('tagsPage.write_placeholder')} />
                            </WithUnit>
                        )}
                    </Field>
                    {bacnet && <p className="text-xs text-muted-foreground">{tr('tagsPage.bacnet_command_hint')}</p>}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => setWriteDialogTag(null)}>{tr('common.cancel')}</Button>
                        {bacnet && (
                            <Button type="button" variant="outline" onClick={() => void handleTagRelease()} disabled={writeLoading}>
                                {tr('tagsPage.release')}
                            </Button>
                        )}
                        <Button type="submit" disabled={writeLoading}>
                            {writeLoading ? tr('tagsPage.writing') : tr('tagsPage.write')}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
