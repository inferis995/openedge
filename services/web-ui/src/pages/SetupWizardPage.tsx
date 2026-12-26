import { useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { AlertTriangle, CheckCircle2, ChevronRight, Loader2 } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectSeparator, SelectTrigger, SelectValue } from '@/components/ui/select';
import { PageHeader } from '@/components/ui/page-header';
import TagImportDialog from '@/components/tags/TagImportDialog';
import { OpcUaBrowseDialog } from '@/components/tags/page/OpcUaBrowseDialog';
import { GatewayDiscoveryDialog, type DiscoveryTarget } from '@/components/gateways/GatewayDiscoveryDialog';
import { DriverIntro } from '@/components/gateways/DriverIntro';
import { DriverPicker } from '@/components/gateways/DriverPicker';
import { ConnectionFields } from '@/components/gateways/ConnectionFields';
import { useConnection } from '@/components/gateways/useConnection';
import { WizardSteps } from '@/components/plant-wizard/WizardSteps';
import { organizationsApi } from '@/api/organizations';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { synopticsApi } from '@/api/synoptics';
import { SYNOPTIC_TEMPLATES, templateLayout, type SynopticTemplateId } from '@/components/synoptics/templates';
import { PLANT_BACKGROUND } from '@/components/synoptics/plantColors';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { discoveryFor, driverInfo, type DriverType } from '@/lib/gatewayDrivers';
import { cleanConnection, newConnection } from '@/lib/gatewayConfig';
import { connectionTestText, type ConnectionTest } from '@/lib/connectionTest';
import { cn } from '@/lib/utils';
import { TAG_DATA_TYPES, type CreateTagDto } from '@/types';

const WIZARD_STEPS = ['site', 'area', 'gateway', 'tags', 'synoptic', 'done'] as const;
type Step = (typeof WIZARD_STEPS)[number];
const NEW = 'new';

/** One step: what it asks, the fields, and the way on. */
function StepPanel({ title, description, children, footer }: { title: ReactNode; description?: ReactNode; children: ReactNode; footer?: ReactNode }) {
    return (
        <section className="min-w-0 self-start rounded-lg border bg-card">
            <div className="border-b px-5 py-4 max-sm:px-4">
                <h2 className="text-lg font-semibold">{title}</h2>
                {description && <p className="mt-0.5 text-sm text-muted-foreground">{description}</p>}
            </div>
            <div className="p-5 max-sm:p-4">{children}</div>
            {footer && <div className="flex flex-wrap items-center gap-2 border-t px-5 py-3 max-sm:px-4">{footer}</div>}
        </section>
    );
}

/**
 * "Nuovo impianto": from nothing to a site with live values, one step at a
 * time: site, area, gateway (with a connection test where the driver has
 * one), its tags (by hand, from a sheet, or found on the network), an
 * optional synoptic from a template, and a last page with where to go next.
 *
 * Every step uses the APIs the separate pages use; nothing here exists only
 * in the wizard. An existing site or area can be picked instead of creating
 * one, so the same path adds a gateway to a plant that is already there.
 */
export default function SetupWizardPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isGlobalAdmin, user } = useAuthStore();
    const { selectedOrgId, setSelectedOrgId, setSelectedSiteId, setSelectedAreaId } = useNavigationStore();

    const [step, setStep] = useState<Step>('site');
    const [busy, setBusy] = useState(false);
    const go = (s: Step) => setStep(s);
    const back = () => setStep(WIZARD_STEPS[Math.max(0, WIZARD_STEPS.indexOf(step) - 1)]);

    // Site
    const orgScoped = !!user?.org_id;
    const [orgId, setOrgId] = useState<number | null>(user?.org_id ?? selectedOrgId ?? null);
    const [newOrgName, setNewOrgName] = useState('');
    const { data: orgs = [] } = useQuery({
        queryKey: ['organizations'],
        queryFn: organizationsApi.getAll,
        enabled: isGlobalAdmin(),
    });
    const { data: sites = [] } = useQuery({
        queryKey: ['wizard-sites', orgId],
        queryFn: () => sitesApi.getAll(orgId as number),
        enabled: !!orgId,
    });
    const [sitePick, setSitePick] = useState<string>(NEW);
    const [siteName, setSiteName] = useState('');
    const [site, setSite] = useState<{ id: number; name: string } | null>(null);

    // Area
    const { data: areas = [] } = useQuery({
        queryKey: ['wizard-areas', site?.id],
        queryFn: () => areasApi.getAll(site?.id),
        enabled: !!site,
    });
    const [areaPick, setAreaPick] = useState<string>(NEW);
    const [areaName, setAreaName] = useState('');
    const [area, setArea] = useState<{ id: number; name: string } | null>(null);

    // Gateway
    const renewables = useOrgModules(orgId)?.has('renewables') ?? true;
    const connection = useConnection();
    const { driver } = connection;
    const [gwName, setGwName] = useState('');
    const [gateway, setGateway] = useState<{ id: number; name: string; driver: DriverType } | null>(null);
    const [savedSig, setSavedSig] = useState('');
    const [test, setTest] = useState<ConnectionTest | null>(null);
    const info = driverInfo(driver);
    const sig = JSON.stringify([driver, gwName.trim(), connection.value]);

    // Tags
    const { data: tagCount = 0, refetch: refetchTags } = useQuery({
        queryKey: ['wizard-tags', gateway?.id],
        queryFn: async () => (await tagsApi.getAll(gateway?.id ?? -1)).length,
        enabled: !!gateway && step === 'tags',
        refetchInterval: step === 'tags' ? 3000 : false,
    });
    const [importOpen, setImportOpen] = useState(false);
    const [browseOpen, setBrowseOpen] = useState(false);
    const [discovery, setDiscovery] = useState<DiscoveryTarget | null>(null);
    const [manual, setManual] = useState<{ code: string; alias: string; data_type: CreateTagDto['data_type'] }>({ code: '', alias: '', data_type: 'REAL' });
    const scan = gateway ? discoveryFor(gateway.driver, { renewables }) : null;

    // Synoptic
    const [template, setTemplate] = useState<SynopticTemplateId>('line');
    const [synName, setSynName] = useState('');
    const [synoptic, setSynoptic] = useState<number | null>(null);

    const run = async (fn: () => Promise<void>) => {
        setBusy(true);
        try {
            await fn();
        } catch (e) {
            showApiError(e);
        } finally {
            setBusy(false);
        }
    };

    const saveSite = () => run(async () => {
        let org = orgId;
        if (!org) {
            org = (await organizationsApi.create({ name: newOrgName.trim() })).id;
            setOrgId(org);
            await qc.invalidateQueries({ queryKey: ['organizations'] });
        }
        setSelectedOrgId(org);
        let s: { id: number; name: string };
        if (sitePick === NEW) {
            s = await sitesApi.create({ org_id: org, name: siteName.trim() });
            await qc.invalidateQueries({ queryKey: ['sites'] });
        } else {
            s = sites.find((x) => String(x.id) === sitePick) as { id: number; name: string };
        }
        setSite({ id: s.id, name: s.name });
        setSelectedSiteId(s.id);
        setAreaPick(NEW);
        go('area');
    });

    const saveArea = () => run(async () => {
        if (!site) return;
        let a: { id: number; name: string };
        if (areaPick === NEW) {
            a = await areasApi.create({ site_id: site.id, org_id: orgId ?? undefined, name: areaName.trim() });
            await qc.invalidateQueries({ queryKey: ['areas'] });
        } else {
            a = areas.find((x) => String(x.id) === areaPick) as { id: number; name: string };
        }
        setArea({ id: a.id, name: a.name });
        setSelectedAreaId(a.id);
        if (!synName) setSynName(t('plantWizard.synoptic_default_name', { area: a.name }));
        go('gateway');
    });

    /** Creates the gateway, or saves what changed since; true when there is one. */
    const saveGateway = async (): Promise<number | null> => {
        if (!area) return null;
        if (gateway && savedSig === sig) return gateway.id;
        const dto = {
            area_id: area.id,
            name: gwName.trim(),
            driver_type: driver,
            scan_rate_ms: 1000,
            enabled: true,
            org_id: orgId ?? undefined,
            connection_config: cleanConnection(driver, connection.value),
        };
        let id = gateway?.id ?? null;
        if (id && gateway?.driver === driver) {
            await gatewaysApi.update(id, dto);
        } else {
            // A different driver is a different gateway: the API does not
            // change a gateway's driver, so the first one is replaced.
            if (id) await gatewaysApi.delete(id);
            id = (await gatewaysApi.create(dto)).id;
        }
        setGateway({ id, name: gwName.trim(), driver });
        setSavedSig(sig);
        await qc.invalidateQueries({ queryKey: ['gateways'] });
        return id;
    };

    /** Saves the gateway and goes on; what is wrong with it is said on its fields. */
    const withGateway = (then: (id: number) => Promise<void> | void) => {
        connection.check();
        setTest(null);
        if (!connection.ready) return;
        void run(async () => {
            let id: number | null;
            try {
                id = await saveGateway();
            } catch (e) {
                connection.refuse(formatApiError(e).message);
                return;
            }
            if (id) await then(id);
        });
    };
    const saveAndTest = () => withGateway(async (id) => setTest(await gatewaysApi.testConnection(id)));
    const gatewayNext = () => withGateway(() => go('tags'));

    const addManualTag = () => run(async () => {
        if (!gateway) return;
        await tagsApi.create({ gateway_id: gateway.id, code: manual.code.trim(), alias: manual.alias.trim() || manual.code.trim(), data_type: manual.data_type, historize: true });
        toast.success(t('plantWizard.tag_added', { name: manual.alias.trim() || manual.code.trim() }));
        setManual((m) => ({ ...m, code: '', alias: '' }));
        await qc.invalidateQueries({ queryKey: ['tags'] });
        void refetchTags();
    });

    const addBrowsedTag = (prefill: Partial<CreateTagDto>) => run(async () => {
        await tagsApi.create({ historize: true, ...prefill } as CreateTagDto);
        toast.success(t('plantWizard.tag_added', { name: prefill.alias || prefill.code }));
        void refetchTags();
    });

    const createSynoptic = () => run(async () => {
        const { id } = await synopticsApi.create({
            name: synName.trim(), site_id: site?.id ?? null, area_id: area?.id ?? null,
            background_color: PLANT_BACKGROUND, canvas_w: 1280, canvas_h: 720, layout: templateLayout(template),
        });
        setSynoptic(id);
        await qc.invalidateQueries({ queryKey: ['synoptics'] });
        go('done');
    });

    const idx = WIZARD_STEPS.indexOf(step);
    const siteReady = (sitePick !== NEW || siteName.trim()) && (orgId || newOrgName.trim());
    const areaReady = areaPick !== NEW || areaName.trim();
    const gatewayReady = !!gwName.trim();
    const steps = WIZARD_STEPS.map((id) => ({
        id,
        label: t(`plantWizard.step_${id}`),
        chosen: { site: site?.name, area: area?.name, gateway: gateway?.name,
            tags: t('plantWizard.tags_found', { count: tagCount }), synoptic: synoptic ? synName : t('plantWizard.skipped'), done: undefined }[id] || undefined,
    }));

    const nextButton = (label: string, onClick: () => void, enabled: boolean) => (
        <Button onClick={onClick} disabled={!enabled || busy} data-testid="wizard-next">
            {busy && <Loader2 size={16} className="animate-spin" aria-hidden />} {label}
        </Button>
    );
    const backButton = (
        <Button variant="outline" onClick={back} disabled={busy}>{t('common.back')}</Button>
    );

    return (
        <div className="max-w-6xl space-y-5">
            <PageHeader title={t('plantWizard.title')} description={t('plantWizard.subtitle')} />

            <div className="grid gap-4 md:grid-cols-[12rem_minmax(0,1fr)] md:gap-6">
                <div className="md:pt-4"><WizardSteps steps={steps} current={idx} /></div>

                {step === 'site' && (
                    <StepPanel title={t('plantWizard.site_title')} description={t('plantWizard.site_desc')}
                        footer={<div className="ml-auto">{nextButton(t('common.next'), () => void saveSite(), !!siteReady)}</div>}>
                        <div className="max-w-md space-y-4">
                            {!orgScoped && orgs.length > 0 && (
                                <Field label={t('common.organization')} htmlFor="wiz-org" hint={orgId ? undefined : t('setup.org_hint')}>
                                    <Select value={orgId ? String(orgId) : NEW} onValueChange={(v) => { setOrgId(v === NEW ? null : Number(v)); setSitePick(NEW); }}>
                                        <SelectTrigger id="wiz-org"><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value={NEW}>{t('setup.new_org')}</SelectItem>
                                            <SelectSeparator />
                                            {orgs.map((o) => <SelectItem key={o.id} value={String(o.id)}>{o.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            )}
                            {!orgScoped && !orgId && (
                                <Field label={t('plantWizard.org_name')} htmlFor="wiz-org-name">
                                    <Input id="wiz-org-name" value={newOrgName} onChange={(e) => setNewOrgName(e.target.value)} placeholder={t('setup.org_ph')} />
                                </Field>
                            )}
                            {sites.length > 0 && (
                                <Field label={t('plantWizard.site_pick')} htmlFor="wiz-site">
                                    <Select value={sitePick} onValueChange={setSitePick}>
                                        <SelectTrigger id="wiz-site"><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value={NEW}>{t('plantWizard.site_new')}</SelectItem>
                                            <SelectSeparator />
                                            {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            )}
                            {sitePick === NEW && (
                                <Field label={t('setup.site')} htmlFor="wiz-site-name">
                                    <Input id="wiz-site-name" value={siteName} onChange={(e) => setSiteName(e.target.value)} placeholder={t('sites.name_placeholder')} />
                                </Field>
                            )}
                        </div>
                    </StepPanel>
                )}

                {step === 'area' && (
                    <StepPanel title={t('plantWizard.area_title')} description={t('plantWizard.area_desc', { site: site?.name })}
                        footer={<>{backButton}<div className="ml-auto">{nextButton(t('common.next'), () => void saveArea(), !!areaReady)}</div></>}>
                        <div className="max-w-md space-y-4">
                            {areas.length > 0 && (
                                <Field label={t('plantWizard.area_pick')} htmlFor="wiz-area">
                                    <Select value={areaPick} onValueChange={setAreaPick}>
                                        <SelectTrigger id="wiz-area"><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value={NEW}>{t('plantWizard.area_new')}</SelectItem>
                                            <SelectSeparator />
                                            {areas.map((a) => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            )}
                            {areaPick === NEW && (
                                <Field label={t('setup.area')} htmlFor="wiz-area-name">
                                    <Input id="wiz-area-name" value={areaName} onChange={(e) => setAreaName(e.target.value)} placeholder={t('areas.name_placeholder')} />
                                </Field>
                            )}
                        </div>
                    </StepPanel>
                )}

                {step === 'gateway' && (
                    <StepPanel title={t('plantWizard.gateway_title')} description={t('plantWizard.gateway_desc', { area: area?.name })}
                        footer={<>
                            {backButton}
                            <div className="ml-auto flex flex-wrap justify-end gap-2">
                                {info?.test && (
                                    <Button variant="outline" onClick={saveAndTest} disabled={!gatewayReady || busy}>
                                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden />}
                                        {gateway && savedSig === sig ? t('setup.retest') : t('setup.connect')}
                                    </Button>
                                )}
                                {nextButton(info?.test && test && !test.success ? t('setup.continue_anyway') : t('plantWizard.save_next'), gatewayNext, gatewayReady)}
                            </div>
                        </>}>
                        <div className="grid gap-5 md:grid-cols-[11.5rem_minmax(0,1fr)] md:gap-0">
                            <DriverPicker value={driver} onChange={(d) => { connection.setDriver(d); setTest(null); }} className="md:border-r md:pr-4" />
                            <div className="min-w-0 max-w-2xl space-y-5 md:pl-6">
                                <DriverIntro driver={driver} picked />
                                <Field label={t('gatewaysPage.name')} htmlFor="wiz-gw-name" className="max-w-md">
                                    <Input id="wiz-gw-name" value={gwName} onChange={(e) => setGwName(e.target.value)} placeholder={t('setup.plc_name_ph')} />
                                </Field>
                                <ConnectionFields driver={driver} value={connection.value} errors={connection.errors}
                                    onChange={(c) => { connection.setValue(c); setTest(null); }} />
                                {connection.refusal
                                    ? <FormError>{connection.refusal}</FormError>
                                    : Object.keys(connection.errors).length > 0 && <FormError>{t('gatewaysPage.form_incomplete')}</FormError>}
                                {!info?.test && <p className="text-xs text-muted-foreground">{t('plantWizard.no_test')}</p>}
                                {test && (
                                    <Alert variant={test.success ? 'success' : 'warning'} role="status">
                                        {test.success ? <CheckCircle2 aria-hidden /> : <AlertTriangle aria-hidden />}
                                        <AlertTitle>{test.success ? t('setup.test_ok') : t('setup.test_fail')}</AlertTitle>
                                        <AlertDescription>
                                            {test.message && <p className="mt-0.5 break-words text-xs text-muted-foreground">{connectionTestText(test, t)}</p>}
                                            {!test.success && <p className="mt-1">{t('setup.test_fail_hint')}</p>}
                                        </AlertDescription>
                                    </Alert>
                                )}
                            </div>
                        </div>
                    </StepPanel>
                )}

                {step === 'tags' && gateway && (
                    <StepPanel title={t('setup.tags_title')} description={t('plantWizard.tags_desc', { gateway: gateway.name })}
                        footer={<>
                            {backButton}
                            <p className="text-sm max-sm:order-first max-sm:w-full sm:ml-auto sm:pr-2" role="status">{t('setup.tags_count', { count: tagCount })}</p>
                            <div className="max-sm:ml-auto">{nextButton(tagCount > 0 ? t('common.next') : t('plantWizard.skip_for_now'), () => go('synoptic'), true)}</div>
                        </>}>
                        <div className="-my-5 divide-y max-sm:-my-4">
                            {/* The quickest first: found on the device, where the protocol can. */}
                            <Way title={t('plantWizard.tags_discover')}
                                text={t(scan || gateway.driver === 'OPC_UA' ? `plantWizard.discover_${scan ?? 'opcua'}` : 'plantWizard.discover_none')}>
                                {(scan || gateway.driver === 'OPC_UA') && (
                                    <Button variant="outline" data-testid="wizard-discovery"
                                        onClick={() => (scan ? setDiscovery({ kind: scan, id: gateway.id, name: gateway.name }) : setBrowseOpen(true))}>
                                        {t('plantWizard.discover_go')}
                                    </Button>
                                )}
                            </Way>
                            <Way title={t('plantWizard.tags_import')} text={t('setup.tags_import_desc')}>
                                <Button variant="outline" onClick={() => setImportOpen(true)}>{t('plantWizard.import_go')}</Button>
                            </Way>
                            <div className="py-4">
                                <p className="text-sm font-semibold">{t('plantWizard.tags_manual')}</p>
                                <form className="mt-3 grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8rem_auto]"
                                    onSubmit={(e) => { e.preventDefault(); if (manual.code.trim() && !busy) void addManualTag(); }}>
                                    <Field label={t('tagsPage.code')} htmlFor="wiz-tag-code">
                                        <Input id="wiz-tag-code" value={manual.code} onChange={(e) => setManual((m) => ({ ...m, code: e.target.value }))}
                                            placeholder={t('plantWizard.tag_code_ph')} spellCheck={false} />
                                    </Field>
                                    <Field label={t('tagsPage.alias_label')} htmlFor="wiz-tag-alias">
                                        <Input id="wiz-tag-alias" value={manual.alias} onChange={(e) => setManual((m) => ({ ...m, alias: e.target.value }))}
                                            placeholder={t('plantWizard.tag_alias_ph')} />
                                    </Field>
                                    <Field label={t('tagsPage.data_type')} htmlFor="wiz-tag-type">
                                        <Select value={manual.data_type} onValueChange={(v) => setManual((m) => ({ ...m, data_type: v as CreateTagDto['data_type'] }))}>
                                            <SelectTrigger id="wiz-tag-type"><SelectValue /></SelectTrigger>
                                            <SelectContent>
                                                {TAG_DATA_TYPES.map((d) => <SelectItem key={d} value={d}>{d}</SelectItem>)}
                                            </SelectContent>
                                        </Select>
                                    </Field>
                                    <Button type="submit" variant="outline" disabled={!manual.code.trim() || busy}>{t('common.add')}</Button>
                                </form>
                            </div>
                        </div>
                        <TagImportDialog open={importOpen} onOpenChange={setImportOpen} gatewayId={gateway.id} driverType={gateway.driver} />
                        {browseOpen && (
                            <OpcUaBrowseDialog open onOpenChange={setBrowseOpen} gatewayId={gateway.id} onPick={(p) => void addBrowsedTag(p)} />
                        )}
                        <GatewayDiscoveryDialog target={discovery} onClose={() => { setDiscovery(null); void refetchTags(); }} />
                    </StepPanel>
                )}

                {step === 'synoptic' && (
                    <StepPanel title={t('plantWizard.synoptic_title')} description={t('plantWizard.synoptic_desc')}
                        footer={<>
                            {backButton}
                            <div className="ml-auto flex flex-wrap justify-end gap-2">
                                <Button variant="outline" onClick={() => go('done')} disabled={busy}>{t('plantWizard.skip')}</Button>
                                {nextButton(t('plantWizard.synoptic_create'), () => void createSynoptic(), !!synName.trim())}
                            </div>
                        </>}>
                        <div className="space-y-5">
                            <div role="group" aria-label={t('plantWizard.synoptic_template')} className="divide-y rounded-md border">
                                {SYNOPTIC_TEMPLATES.map((id) => (
                                    <button key={id} type="button" onClick={() => setTemplate(id)} aria-pressed={template === id}
                                        className={cn('flex w-full items-start gap-3 px-4 py-3 text-left focus-visible:-outline-offset-2', template === id ? 'bg-primary/8' : 'hover:bg-accent')}>
                                        <span aria-hidden className={cn('mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border', template === id ? 'border-primary' : 'border-input')}>
                                            {template === id && <span className="size-2 rounded-full bg-primary" />}
                                        </span>
                                        <span>
                                            <span className="block text-sm font-medium">{t(`synopticTemplates.${id}`)}</span>
                                            <span className="block text-sm text-muted-foreground">{t(`synopticTemplates.${id}_desc`)}</span>
                                        </span>
                                    </button>
                                ))}
                            </div>
                            <Field label={t('plantWizard.synoptic_name')} htmlFor="wiz-syn-name" hint={t('synopticTemplates.after')} className="max-w-md">
                                <Input id="wiz-syn-name" value={synName} onChange={(e) => setSynName(e.target.value)} />
                            </Field>
                        </div>
                    </StepPanel>
                )}

                {step === 'done' && (
                    <StepPanel title={t('plantWizard.done_title')}
                        description={t('plantWizard.done_desc', { site: site?.name, area: area?.name, gateway: gateway?.name, count: tagCount })}
                        footer={
                            <Button variant="outline" onClick={() => {
                                setStep('gateway'); setGateway(null); setGwName(''); setSavedSig(''); setTest(null);
                                connection.setDriver(driver); connection.setValue(newConnection(driver)); // setDriver: no save of this one was tried
                            }}>
                                {t('plantWizard.another_gateway', { area: area?.name })}
                            </Button>
                        }>
                        <ul className="-mx-5 -my-5 divide-y max-sm:-mx-4 max-sm:-my-4">
                            {([
                                gateway && [`/tags?gateway_id=${gateway.id}`, 'plantWizard.next_tags', 'plantWizard.next_tags_desc'],
                                ['/trend', 'setup.next_trend', 'plantWizard.next_trend_desc'],
                                synoptic ? [`/synoptics/${synoptic}/edit`, 'plantWizard.next_synoptic', 'plantWizard.next_synoptic_desc']
                                    : ['/synoptics', 'setup.next_synoptic', 'plantWizard.next_synoptic_desc'],
                                gateway && [`/tags?gateway_id=${gateway.id}`, 'setup.next_alarms', 'plantWizard.next_alarms_desc'],
                                ['/gateways', 'plantWizard.next_gateways', 'plantWizard.next_gateways_desc'],
                                ['/', 'plantWizard.next_dashboard', 'plantWizard.next_dashboard_desc'],
                            ].filter(Boolean) as [string, string, string][]).map(([to, key, desc]) => (
                                <li key={key}>
                                    <Link to={to} className="flex items-center justify-between gap-4 px-5 py-3 hover:bg-accent focus-visible:-outline-offset-2 max-sm:px-4">
                                        <span>
                                            <span className="block text-sm font-medium">{t(key)}</span>
                                            <span className="block text-sm text-muted-foreground">{t(desc)}</span>
                                        </span>
                                        <ChevronRight size={16} className="shrink-0 text-muted-foreground" aria-hidden />
                                    </Link>
                                </li>
                            ))}
                        </ul>
                    </StepPanel>
                )}
            </div>
        </div>
    );
}

/** One way to get the tags in: what it does on the left, its button on the right. */
function Way({ title, text, children }: { title: string; text: string; children?: ReactNode }) {
    return (
        <div className="flex items-center justify-between gap-x-6 gap-y-3 py-4 max-sm:flex-col max-sm:items-stretch">
            <div className="min-w-0">
                <p className="text-sm font-semibold">{title}</p>
                <p className="mt-0.5 text-sm text-muted-foreground">{text}</p>
            </div>
            {children}
        </div>
    );
}
