import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { toast } from 'sonner';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { AreaField } from '@/components/gateways/AreaField';
import { SettingFields } from '@/components/gateways/ConnectionFields';
import { FieldGrid, FormSection, ToggleRow } from '@/components/gateways/formParts';
import { useConnection } from '@/components/gateways/useConnection';
import { Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { formatApiError } from '@/lib/api-error-handler';
import { changed, copyConnection, hasSpare, ownFields, pairFields } from '@/lib/gatewayConfig';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';

/** "Pompa 1" is followed by "Pompa 2". */
const nextName = (name: string) => (/\d+$/.test(name) ? name.replace(/\d+$/, (n) => String(Number(n) + 1).padStart(n.length, '0')) : `${name} 2`);

/** Among how many of its tags an example is looked for. */
const EXAMPLES = 200;

/** Another gateway like this one, for a machine like its own: only what differs is asked. */
export function CopyGatewayDialog({ gateway, onClose }: { gateway: Gateway; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const { driver, value, setValue, errors, check, refuse, refusal, problems } = useConnection(gateway);
    const [name, setName] = useState(nextName(gateway.name));
    const [area, setArea] = useState(String(gateway.area_id));
    const [inNames, setInNames] = useState({ from: '', to: '' });
    const [inAddresses, setInAddresses] = useState({ from: '', to: '' });
    const [enabled, setEnabled] = useState(true);
    const [tried, setTried] = useState(false);
    const [saving, setSaving] = useState(false);
    const { data: page } = useQuery({
        queryKey: ['tags', 'copy-examples', gateway.id],
        queryFn: () => tagsApi.getPage({ gateway_id: gateway.id }, EXAMPLES, 0),
    });
    const tags = page?.tags ?? [];
    const saved = gateway.connection_config;
    const address = pairFields(driver, value);
    const own = ownFields(driver, saved);
    const asked = [...address, ...own].map((f) => f.key);
    const connection = copyConnection(driver, saved, value);

    // The first field to put right is where the cursor goes.
    const form = useRef<HTMLFormElement>(null);
    const [refusals, setRefusals] = useState(0);
    useEffect(() => {
        if (refusals > 0) form.current?.querySelector<HTMLElement>('[aria-invalid=true]')?.focus();
    }, [refusals]);

    const save = async (e: FormEvent) => {
        e.preventDefault();
        setTried(true);
        check();
        if (saving) return;
        if (!name.trim() || asked.some((key) => problems[key])) return setRefusals((n) => n + 1);
        setSaving(true);
        try {
            const copy = await gatewaysApi.copy(gateway.id, {
                name: name.trim(),
                area_id: Number(area),
                enabled,
                ...(connection && { connection_config: connection }),
                ...(inNames.from && { replace_in_names: inNames }),
                ...(inAddresses.from && { replace_in_addresses: inAddresses }),
            });
            void qc.invalidateQueries({ queryKey: ['gateways'] });
            void qc.invalidateQueries({ queryKey: ['tags'] });
            toast.success(t('gatewayCopy.done', {
                name: copy.name, tags: t('gatewayCopy.done_tags', { count: copy.tags }), alarms: t('gatewayCopy.done_alarms', { count: copy.alarms }),
            }));
            onClose();
            navigate(`/gateways/${copy.id}`);
        } catch (err) {
            refuse(formatApiError(err).message, asked);
            setRefusals((n) => n + 1);
            setSaving(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('gatewayCopy.title', { name: gateway.name })}</DialogTitle>
                    <DialogDescription>{t('gatewayCopy.desc')}</DialogDescription>
                </DialogHeader>
                <form ref={form} id="copy-gateway" onSubmit={(e) => void save(e)} className="space-y-5" noValidate>
                    <FieldGrid>
                        <Field label={t('gatewaysPage.name')} htmlFor="copy-name" error={tried && !name.trim() ? t('gatewaysPage.required') : undefined} className="col-span-2">
                            <Input id="copy-name" value={name} onChange={(e) => setName(e.target.value)} aria-invalid={tried && !name.trim()} />
                        </Field>
                        <AreaField id="copy-area" value={area} onChange={setArea} className="col-span-2" />
                    </FieldGrid>
                    {address.length > 0 && (
                        <FormSection title={t('gatewayCopy.device')}>
                            <SettingFields driver={driver} fields={address} value={value} onChange={setValue} errors={errors} />
                            {!changed(address, driver, saved, value)
                                ? <p className="text-sm text-status-warning">{t('gatewayCopy.same_device')}</p>
                                : hasSpare(saved) && <p className="text-sm text-muted-foreground">{t('gatewayCopy.no_spare')}</p>}
                        </FormSection>
                    )}
                    {own.length > 0 && (
                        <FormSection title={t('gatewayCopy.machine')}>
                            <SettingFields driver={driver} fields={own} value={value} onChange={setValue} errors={errors} />
                            <p className={cn('text-sm', changed(own, driver, saved, value) ? 'text-muted-foreground' : 'text-status-warning')}>{t(`gatewayCopy.machine_${driver}`)}</p>
                        </FormSection>
                    )}
                    {tags.length > 0 && (
                        <FormSection title={t('gatewayCopy.tags', { count: page?.total ?? 0 })}>
                            <Replace id="copy-names" label={t('gatewayCopy.in_names')} value={inNames} onChange={setInNames} texts={tags.map((x) => x.alias)} />
                            <Replace id="copy-addresses" label={t('gatewayCopy.in_addresses')} value={inAddresses} onChange={setInAddresses} texts={tags.map((x) => x.code)} />
                        </FormSection>
                    )}
                    <div className="border-t">
                        <ToggleRow label={t('gatewayCopy.start')} hint={t('gatewayCopy.start_hint')} checked={enabled} onChange={setEnabled} />
                    </div>
                    <FormError>{refusal ?? (tried && (!name.trim() || asked.some((key) => errors[key])) && t('gatewaysPage.form_incomplete'))}</FormError>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="copy-gateway" disabled={saving}>
                        {saving && <Loader2 size={16} className="animate-spin" aria-hidden />}
                        {t('gatewayCopy.go')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** Find and replace, with what becomes of the first tag it changes. */
function Replace({ id, label, value, onChange, texts }: {
    id: string;
    label: string;
    value: { from: string; to: string };
    onChange: (v: { from: string; to: string }) => void;
    texts: string[];
}) {
    const { t } = useTranslation();
    const found = value.from ? texts.find((x) => x.includes(value.from)) : texts[0];
    return (
        <fieldset>
            <legend className="mb-2 text-sm">{label}</legend>
            <FieldGrid>
                <Field label={t('gatewayCopy.from')} htmlFor={`${id}-from`} className="col-span-2 max-sm:col-span-1">
                    <Input id={`${id}-from`} value={value.from} onChange={(e) => onChange({ ...value, from: e.target.value })} spellCheck={false} autoComplete="off" />
                </Field>
                <Field label={t('gatewayCopy.to')} htmlFor={`${id}-to`} className="col-span-2 max-sm:col-span-1">
                    <Input id={`${id}-to`} value={value.to} onChange={(e) => onChange({ ...value, to: e.target.value })} spellCheck={false} autoComplete="off" />
                </Field>
            </FieldGrid>
            <p className="mt-1.5 break-words text-xs text-muted-foreground" aria-live="polite">
                {!value.from ? t('gatewayCopy.example_same', { text: found })
                    : found === undefined ? t('gatewayCopy.example_none', { from: value.from })
                        : t('gatewayCopy.example', { before: found, after: found.split(value.from).join(value.to) })}
            </p>
        </fieldset>
    );
}
