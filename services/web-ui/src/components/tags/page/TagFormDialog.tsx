import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { toast } from 'sonner';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { TagAlarmsTab } from '@/components/tags/TagAlarmsTab';
import { TagForecastTab } from '@/components/tags/TagForecastTab';
import { TriangleAlert } from '@/components/icons';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FormError } from '@/components/ui/field';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import type { LiveValue } from '@/hooks/useRealtime';
import { formatApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { driverLabel, gatewayName, isCalculated } from '@/lib/gatewayDrivers';
import { qualityHint } from '@/lib/quality';
import type { Gateway, Tag, TagFields } from '@/types';
import { changedFields, fieldsOf, fitted, forcedNow, NEW_TAG, refusalOf, refusalProblem, refusalText, tagProblems, type Problems } from '../tagFields';
import { ForcedNote } from './ForcedNote';
import { TagConfigForm } from './TagConfigForm';
import { TagRevisions } from './TagRevisions';
import { TagStateBadge } from './TagStateBadge';
import { TagUsage } from './TagUsage';
import { usesText } from './tagUse';
import { formatTagValue } from './tagValue';

interface Props {
    /** The tag being edited; null for a new one. Its caller mounts the dialog afresh each time. */
    editing: Tag | null;
    /** A new tag's fields filled in advance (a node picked in the OPC UA browser). */
    prefill?: Partial<TagFields>;
    /** The gateway of the tag, or the one a new tag goes to. */
    gateway: Gateway;
    live?: LiveValue;
    forecastAvailable: boolean;
    onClose: () => void;
    /** The tag, or its alarms, are not what they were. */
    onChanged: () => void;
}

/**
 * A tag, new or saved: its settings, and for a saved one its alarms, its
 * forecast, where it is used and how it changed in time.
 */
export function TagFormDialog({ editing, prefill, gateway, live, forecastAvailable, onClose, onChanged }: Props) {
    const { t } = useTranslation();
    // The saved tag as the server last gave it: what is sent is what differs from it.
    const [saved, setSaved] = useState(editing);
    const [draft, setDraft] = useState<TagFields>(() => fieldsOf(editing ?? { historize: true, ...prefill }));
    const [tab, setTab] = useState('config');
    const [tried, setTried] = useState(false);
    const [refused, setRefused] = useState<Problems>({});
    const [error, setError] = useState('');
    const [changedElsewhere, setChangedElsewhere] = useState(false);
    const [busy, setBusy] = useState(false);

    const patch = (p: Partial<TagFields>) => {
        setDraft((d) => ({ ...d, ...p }));
        setRefused((r) => Object.fromEntries(Object.entries(r).filter(([name]) => !(name in p))));
        setError('');
    };
    const problems: Problems = { ...(tried ? tagProblems(fitted(draft, gateway.driver_type), gateway.driver_type) : {}), ...refused };

    // The first field to put right is where the cursor goes; a problem that no field holds is brought into view.
    const body = useRef<HTMLFormElement>(null);
    const nameRef = useRef<HTMLInputElement>(null);
    const [refusals, setRefusals] = useState(0);
    useEffect(() => {
        if (refusals === 0) return;
        const wrong = body.current?.querySelector<HTMLElement>('[aria-invalid=true]');
        if (wrong) wrong.focus();
        else body.current?.querySelector('[role=alert]')?.scrollIntoView?.({ block: 'center' });
    }, [refusals]);

    /** What takes the place of the tag on screen: just read, or taken back to an older version. */
    const show = (tag: Tag, keep: Partial<TagFields> = {}) => {
        setSaved(tag);
        setDraft({ ...fieldsOf(tag), ...keep });
        setChangedElsewhere(false);
        setRefused({});
        setError('');
    };
    const reload = async () => {
        if (!saved) return;
        try {
            show(await tagsApi.get(saved.id), changedFields(fieldsOf(saved), draft));
            toast.info(t('tagForm.reloaded'));
        } catch (err) {
            setError(formatApiError(err).message);
        }
    };

    const save = async () => {
        setTried(true);
        const next = fitted(draft, gateway.driver_type);
        if (busy) return;
        if (Object.keys(tagProblems(next, gateway.driver_type)).length > 0) return setRefusals((n) => n + 1);
        const changes = changedFields(saved ? fieldsOf(saved) : NEW_TAG, next);
        if (saved && Object.keys(changes).length === 0) return onClose();
        setBusy(true);
        try {
            if (saved && ('data_type' in changes || 'eu_unit' in changes)) {
                const uses = await tagsApi.usage(saved.id);
                if (uses.length > 0 && !(await confirmAction({
                    title: t('tagForm.confirm_used_title'), description: t('tagForm.confirm_type_unit', { uses: usesText(t, uses) }), confirmLabel: t('tagForm.confirm_change'),
                }))) return;
            }
            const { code, alias, data_type } = next;
            const got = saved
                ? await tagsApi.update(saved.id, { ...changes, rev: saved.rev })
                : await tagsApi.create({ ...changes, gateway_id: gateway.id, code, alias, data_type });
            toast.success(t(saved ? 'tagForm.saved' : 'tagForm.created'),
                next.write_access !== 'none' && got?.write_access === 'none' ? { description: t('tagForm.made_read_only') } : undefined);
            onChanged();
            onClose();
        } catch (err) {
            const { message, code } = formatApiError(err);
            if (code === 'tag_changed') return setChangedElsewhere(true);
            const refusal = refusalOf(err);
            if (refusal?.field && refusal.field in NEW_TAG) setRefused({ [refusal.field]: refusalProblem(refusal) });
            else setError(refusal ? refusalText(t, refusal) : message);
            setRefusals((n) => n + 1);
        } finally {
            setBusy(false);
        }
    };

    const calculated = isCalculated(gateway.driver_type);
    const where = t('tagsPage.create_desc', { gateway: gatewayName(gateway), driver: driverLabel(gateway.driver_type) });
    const tabs = saved ? [
        ['alarms', t('tagsPage.tab_alarms')],
        ...(forecastAvailable && saved.data_type !== 'STRING' ? [['forecast', t('forecast.tab')]] : []),
        ['usage', t('tagForm.tab_usage')],
        ['changes', t('tagForm.tab_changes')],
    ] : [];

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-w-2xl content-start outline-none" onOpenAutoFocus={(e) => {
                // A new tag starts from its name; a saved one opens to be read, not on the ring of the first tab.
                e.preventDefault();
                if (editing) (e.currentTarget as HTMLElement).focus();
                else nameRef.current?.focus();
            }}>
                <DialogHeader>
                    <DialogTitle>{saved?.alias ?? t('tagsPage.create_title')}</DialogTitle>
                    <DialogDescription>{where}</DialogDescription>
                </DialogHeader>
                {saved && <Now tag={saved} live={live} diagnosed={!calculated} />}
                <Tabs value={tab} onValueChange={setTab} className="w-full min-w-0">
                    {tabs.length > 0 && (
                        <TabsList>
                            <TabsTrigger value="config">{t('tagForm.tab_config')}</TabsTrigger>
                            {tabs.map(([value, label]) => <TabsTrigger key={value} value={value}>{label}</TabsTrigger>)}
                        </TabsList>
                    )}
                    <TabsContent value="config" className={tabs.length > 0 ? undefined : 'mt-0'}>
                        <form ref={body} noValidate onSubmit={(e) => { e.preventDefault(); void save(); }} className="space-y-4">
                            {/* Afresh when the tag under it is another version: the editors of a list keep their own rows. */}
                            <TagConfigForm key={saved?.rev ?? 0} tag={draft} tagId={saved?.id} patch={patch} problems={problems} gateway={gateway} nameRef={nameRef} />
                            {changedElsewhere && (
                                <Alert variant="warning">
                                    <TriangleAlert aria-hidden />
                                    <div className="flex flex-wrap items-center justify-between gap-2">
                                        <p>{t('tagForm.changed_elsewhere')}</p>
                                        <Button type="button" variant="outline" size="sm" onClick={() => void reload()}>{t('tagForm.reload')}</Button>
                                    </div>
                                </Alert>
                            )}
                            <FormError>{error || (Object.keys(problems).length > 0 && t('gatewaysPage.form_incomplete'))}</FormError>
                            <DialogFooter>
                                <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                                <Button type="submit" disabled={busy || changedElsewhere}>{t(saved ? 'tagsPage.update_submit' : 'tagsPage.create_submit')}</Button>
                            </DialogFooter>
                        </form>
                    </TabsContent>
                    {saved && (
                        <>
                            <TabsContent value="alarms">
                                <TagAlarmsTab tagId={saved.id} dataType={saved.data_type} unit={saved.eu_unit || undefined} decimals={saved.eu_decimals} onSave={onChanged} />
                            </TabsContent>
                            <TabsContent value="forecast"><TagForecastTab tagId={saved.id} unit={saved.eu_unit || undefined} /></TabsContent>
                            <TabsContent value="usage"><TagUsage tagId={saved.id} /></TabsContent>
                            <TabsContent value="changes"><TagRevisions tag={saved} onRestored={(tag) => { show(tag); onChanged(); }} /></TabsContent>
                        </>
                    )}
                </Tabs>
            </DialogContent>
        </Dialog>
    );
}

/** The value now and, when it is not to be trusted, why, in the driver's own words too. */
function Now({ tag, live, diagnosed }: { tag: Tag; live?: LiveValue; diagnosed: boolean }) {
    const { t } = useTranslation();
    const well = live?.quality === 0;
    const { data } = useQuery({
        queryKey: ['gateway-diagnostics', tag.gateway_id], queryFn: () => gatewaysApi.diagnostics(tag.gateway_id),
        enabled: diagnosed && !!live && !well && live.reason !== 'manual',
    });
    if (forcedNow(tag) !== null) return <ForcedNote tag={tag} />;
    const said = data?.driver?.problems?.find((p) => p.tag_id === tag.id)?.message;
    return (
        <div className="space-y-1 border-b pb-3 text-sm">
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className="text-muted-foreground">{t('tagForm.now')}</span>
                <span className="text-lg font-semibold leading-tight">
                    {formatTagValue(tag, live?.value)}{tag.eu_unit && live?.value != null && <span className="ml-1 text-sm font-normal text-muted-foreground">{tag.eu_unit}</span>}
                </span>
                <TagStateBadge live={live} />
            </div>
            {!well && <p className="text-muted-foreground">{qualityHint(t, live?.quality, live?.reason)}</p>}
            {said && <p className="font-mono text-xs text-muted-foreground wrap-anywhere">{said}</p>}
        </div>
    );
}
