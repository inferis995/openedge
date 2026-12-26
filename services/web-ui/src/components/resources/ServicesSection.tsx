// The services the resources can offer, for the administrators: what each
// costs by the hour and by the kWh.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';

import { resourcesApi, type Resource, type Service } from '@/api/resources';
import { RowActions } from '@/components/table/RowActions';
import { Section } from '@/components/verticals/kit';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { money } from '@/lib/buildings';
import { confirmAction } from '@/lib/confirm';
import { RUN_THRESHOLD_KW, serviceForm, serviceInput, serviceProblem, unitPrice } from '@/lib/resources';
import { FormField, FormFooter, NumberInput, Refusal } from './common';
import { useReread, useResourceSettings, useServices } from './useResources';

export function ServiceDialog({ service, onClose }: { service?: Service; onClose: () => void }) {
    const { t } = useTranslation();
    const reread = useReread();
    const [f, setF] = useState(() => serviceForm(service));
    const save = useMutation({
        mutationFn: () => resourcesApi.saveService(serviceInput(f), service?.id),
        onSuccess: () => { reread(); showApiSuccess(t('res.saved')); onClose(); },
    });
    const problem = serviceProblem(f);
    const field = (k: keyof typeof f) => ({ id: `sv-${k}`, value: f[k], onChange: (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value }) });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader><DialogTitle>{service ? t('res.service.edit', { code: service.code }) : t('res.service.new')}</DialogTitle></DialogHeader>
                <form id="service" className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <FormField id="sv-code" label={t('res.service.code')}><Input {...field('code')} maxLength={64} autoComplete="off" /></FormField>
                    <FormField id="sv-name" label={t('res.service.name')}><Input {...field('name')} maxLength={120} /></FormField>
                    <FormField id="sv-rate_per_hour" label={t('res.service.rate')}><NumberInput {...field('rate_per_hour')} placeholder="0" /></FormField>
                    <FormField id="sv-price_kwh" label={t('res.service.price')} hint={t('res.service.price_hint')}><NumberInput {...field('price_kwh')} /></FormField>
                    <FormField id="sv-run_threshold_kw" label={t('res.service.threshold')} hint={t('res.service.threshold_hint')} className="sm:col-span-2">
                        <NumberInput {...field('run_threshold_kw')} placeholder={String(RUN_THRESHOLD_KW)} />
                    </FormField>
                    <div className="sm:col-span-2"><Refusal error={save.error} /></div>
                </form>
                <FormFooter form="service" problem={problem && t(`res.service.problem.${problem}`)} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}

export function ServicesSection({ resources }: { resources: Resource[] }) {
    const { t, i18n } = useTranslation();
    const reread = useReread();
    const services = useServices();
    const { data: settings } = useResourceSettings();
    const [editing, setEditing] = useState<Service | 'new' | null>(null);
    const remove = useMutation({
        mutationFn: (id: number) => resourcesApi.removeService(id),
        onSuccess: () => { reread(); showApiSuccess(t('res.deleted')); },
        onError: (e) => showApiError(e),
    });
    const offeredBy = (s: Service) => resources.filter((r) => r.services.some((p) => p.service_id === s.id)).map((r) => r.code).join(', ');
    const askRemove = async (s: Service) => {
        const used = offeredBy(s);
        if (used) { showApiError(new Error(t('res.service.in_use', { code: s.code, resources: used }))); return; }
        if (await confirmAction({ title: t('res.service.delete_title', { code: s.code }), destructive: true })) remove.mutate(s.id);
    };
    return (
        <Section title={t('res.service.title')} description={t('res.service.help')}
            actions={<Button size="sm" variant="outline" onClick={() => setEditing('new')}><Plus size={16} aria-hidden />{t('res.service.new')}</Button>}>
            <QueryState isLoading={services.isLoading} error={services.error} onRetry={() => void services.refetch()} errorTitle={t('res.service.load_failed')}>
                {services.data?.length === 0 ? <Card className="p-4 text-sm text-muted-foreground">{t('res.service.empty')}</Card> : (
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('res.service.code')}</TableHead>
                                    <TableHead className="text-right">{t('res.service.rate')}</TableHead>
                                    <TableHead className="text-right">{t('res.service.price')}</TableHead>
                                    <TableHead>{t('res.service.used_by')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {(services.data ?? []).map((s) => (
                                    <TableRow key={s.id}>
                                        <TableCell><div><span className="font-medium">{s.code}</span>{s.name && <span className="block text-xs text-muted-foreground">{s.name}</span>}</div></TableCell>
                                        <TableCell className="text-right">{money(s.rate_per_hour, i18n.language, settings?.currency)}</TableCell>
                                        <TableCell className="text-right">
                                            {s.price_kwh === null ? <span className="text-muted-foreground">{t('res.service.price_org')}</span> : unitPrice(s.price_kwh, i18n.language, settings?.currency)}
                                        </TableCell>
                                        <TableCell>{offeredBy(s) || <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell className="text-right">
                                            <RowActions label={s.code} actions={[
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(s) },
                                                { id: 'delete', label: t('common.delete'), onSelect: () => void askRemove(s), destructive: true, separatorBefore: true },
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            {editing && <ServiceDialog service={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
        </Section>
    );
}
