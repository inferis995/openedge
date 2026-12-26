import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { tagsApi } from '@/api/tags';
import { CircleAlert, CircleCheck, TriangleAlert } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import type { LiveValue } from '@/hooks/useRealtime';
import { QUALITY_GOOD } from '@/lib/quality';
import { cn } from '@/lib/utils';
import type { Tag } from '@/types';
import { forcedNow, problemText, type Problem } from '../tagFields';
import { TagStateBadge } from './TagStateBadge';
import { exactText, parseValue, proposedValue, shownLimit, writeRange } from './tagValue';
import { ValueInput } from './ValueInput';
import { answered, refused, type Outcome } from './writeOutcome';

const ICONS = { success: CircleCheck, warning: TriangleAlert, destructive: CircleAlert };

/** Writes one value to the device and says what became of it. */
export function TagWriteDialog({ tag, driver, live, onClose }: { tag: Tag; driver?: string; live?: LiveValue; onClose: () => void }) {
    const { t } = useTranslation();
    const [text, setText] = useState(() => proposedValue(tag, live));
    const [problem, setProblem] = useState<Problem>();
    const [sending, setSending] = useState(false);
    const [outcome, setOutcome] = useState<Outcome>();
    const range = writeRange(tag);
    const [min, max] = range.map((v) => (v === null ? null : [shownLimit(v), tag.eu_unit].filter(Boolean).join(' ')));
    const limits = min && max ? t('tagWrite.range', { min, max }) : min ? t('tagWrite.range_from', { min }) : max ? t('tagWrite.range_to', { max }) : undefined;

    const send = async (action: () => Promise<Outcome>) => {
        setSending(true);
        setOutcome(undefined);
        try {
            setOutcome(await action());
        } catch (err) {
            setOutcome(refused(t, err));
        } finally {
            setSending(false);
        }
    };
    const write = () => {
        const parsed = parseValue(tag, text, range);
        setProblem('problem' in parsed ? parsed.problem : undefined);
        if ('value' in parsed) void send(async () => answered(t, tag, await tagsApi.writeTag(tag.id, parsed.value)));
    };
    const Icon = outcome && ICONS[outcome.tone];

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="outline-none sm:max-w-md" onOpenAutoFocus={(e) => {
                // On the first of two choices the focus would look like the choice.
                if (tag.data_type !== 'BOOL') return;
                e.preventDefault();
                (e.currentTarget as HTMLElement).focus();
            }}>
                <DialogHeader>
                    <DialogTitle>{t('tagWrite.title', { name: tag.alias })}</DialogTitle>
                    <DialogDescription>{t('tagWrite.subtitle')}</DialogDescription>
                </DialogHeader>
                <form className="contents" onSubmit={(e) => { e.preventDefault(); write(); }}>
                    <DetailList>
                        <DetailItem label={t('tags.fields.code')}><span className="font-mono text-xs">{tag.code}</span></DetailItem>
                        <DetailItem label={t('tagWrite.current')}>
                            <span className="flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
                                <span>
                                    <span className={cn('text-lg font-semibold leading-tight', live?.quality !== QUALITY_GOOD && 'text-muted-foreground')}>{exactText(tag, live?.value)}</span>
                                    {tag.eu_unit && live?.value != null && <span className="ml-1 font-normal text-muted-foreground">{tag.eu_unit}</span>}
                                </span>
                                <TagStateBadge live={live} />
                            </span>
                        </DetailItem>
                    </DetailList>
                    <Field label={t('tagWrite.new')} htmlFor="tag-write-value" hint={limits} error={problemText(t, problem)}>
                        <ValueInput id="tag-write-value" label={t('tagWrite.new')} tag={tag} value={text} onValueChange={(v) => { setText(v); setProblem(undefined); }} invalid={!!problem} />
                    </Field>
                    {driver === 'BACNET_IP' && <p className="text-xs text-muted-foreground">{t('tagWrite.bacnet_hint')}</p>}
                    {forcedNow(tag) !== null && <Alert variant="warning"><TriangleAlert aria-hidden /><p>{t('tagWrite.forced_hint')}</p></Alert>}
                    {outcome && Icon && (
                        <Alert variant={outcome.tone}>
                            <Icon aria-hidden />
                            <AlertTitle>{outcome.title}</AlertTitle>
                            {outcome.text && <AlertDescription>{outcome.text}</AlertDescription>}
                        </Alert>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t(outcome ? 'common.close' : 'common.cancel')}</Button>
                        {driver === 'BACNET_IP' && (
                            <Button type="button" variant="outline" disabled={sending} onClick={() => void send(async () => answered(t, tag, await tagsApi.releaseTag(tag.id), true))}>
                                {t('tagWrite.release')}
                            </Button>
                        )}
                        <Button type="submit" disabled={sending}>{t(sending ? 'tagWrite.sending' : 'tagWrite.submit')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
