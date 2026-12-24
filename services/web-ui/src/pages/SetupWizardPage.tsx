import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import {
    ArrowLeft, Building2, CheckCircle2, Cpu, Factory, FileSpreadsheet, LayoutTemplate, Loader2, MapPin, PartyPopper,
    Plus, Rocket, ScanSearch, Tags, XCircle,
} from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import TagImportDialog from '@/components/tags/TagImportDialog';
import { OpcUaBrowseDialog } from '@/components/tags/page/OpcUaBrowseDialog';
import { GatewayDiscoveryDialog, type DiscoveryTarget } from '@/components/gateways/GatewayDiscoveryDialog';
import { GatewayConnectionFields } from '@/components/plant-wizard/GatewayConnectionFields';
import { organizationsApi } from '@/api/organizations';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { synopticsApi } from '@/api/synoptics';
import { SYNOPTIC_TEMPLATES, templateLayout, type SynopticTemplateId } from '@/components/synoptics/templates';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { showApiError } from '@/lib/api-error-handler';
import { DRIVERS, discoveryFor, driverInfo, type DriverInfo, type DriverType } from '@/lib/gatewayDrivers';
import { cleanConnection, connectionReady, defaultConnection, type ConnectionConfig } from '@/lib/wizardConnection';
import { cn } from '@/lib/utils';
import type { CreateGatewayDto, CreateTagDto } from '@/types';

const WIZARD_STEPS = ['site', 'area', 'gateway', 'tags', 'synoptic', 'done'] as const;
type Step = (typeof WIZARD_STEPS)[number];
const NEW = 'new';
const FAMILIES: DriverInfo['family'][] = ['plc', 'building', 'meter', 'telecontrol', 'iot', 'it'];

/**
 * "Nuovo impianto": from nothing to a site with live values, one step at a
 * time — site, area, gateway (with a connection test where the driver has
 * one), its tags (by hand, from a sheet, or found on the network), an
 * optional synoptic from a template — and a last page with where to go next.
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

    // ── Site ────────────────────────────────────────────────────────────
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

    // ── Area ────────────────────────────────────────────────────────────
    const { data: areas = [] } = useQuery({
        queryKey: ['wizard-areas', site?.id],
        queryFn: () => areasApi.getAll(site?.id),
        enabled: !!site,
    });
    const [areaPick, setAreaPick] = useState<string>(NEW);
    const [areaName, setAreaName] = useState('');
    const [area, setArea] = useState<{ id: number; name: string } | null>(null);

    // ── Gateway ─────────────────────────────────────────────────────────
    const renewables = useOrgModules(orgId)?.has('renewables') ?? true;
    const [driver, setDriver] = useState<DriverType>('S7');
    const [gwName, setGwName] = useState('');
    const [conn, setConn] = useState<ConnectionConfig>(() => defaultConnection('S7'));
    const [gateway, setGateway] = useState<{ id: number; name: string; driver: DriverType } | null>(null);
    const [savedSig, setSavedSig] = useState('');
    const [test, setTest] = useState<{ success: boolean; message: string } | null>(null);
    const info = driverInfo(driver);
    const sig = JSON.stringify([driver, gwName.trim(), conn]);
    const pickDriver = (d: DriverType) => {
        setDriver(d);
        setConn(defaultConnection(d));
        setTest(null);
    };

    // ── Tags ────────────────────────────────────────────────────────────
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

    // ── Synoptic ────────────────────────────────────────────────────────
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
        const connection_config = cleanConnection(driver, conn);
        const dto = {
            area_id: area.id,
            name: gwName.trim(),
            driver_type: driver,
            ip_address: typeof connection_config.ip_address === 'string' ? connection_config.ip_address : '',
            scan_rate_ms: 1000,
            enabled: true,
            org_id: orgId ?? undefined,
            connection_config,
        } as CreateGatewayDto & { connection_config: ConnectionConfig };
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

    const saveAndTest = () => run(async () => {
        setTest(null);
        const id = await saveGateway();
        if (id) setTest(await gatewaysApi.testConnection(id));
    });

    const gatewayNext = () => run(async () => {
        if (await saveGateway()) go('tags');
    });

    const addManualTag = () => run(async () => {
        if (!gateway) return;
        await tagsApi.create({ gateway_id: gateway.id, code: manual.code.trim(), alias: manual.alias.trim() || undefined, data_type: manual.data_type, historize: true });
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
            background_color: '#0f172a', canvas_w: 1280, canvas_h: 720, layout: templateLayout(template),
        });
        setSynoptic(id);
        await qc.invalidateQueries({ queryKey: ['synoptics'] });
        go('done');
    });

    const idx = WIZARD_STEPS.indexOf(step);
    const siteReady = (sitePick !== NEW || siteName.trim()) && (orgId || newOrgName.trim());
    const areaReady = areaPick !== NEW || areaName.trim();
    const gatewayReady = !!gwName.trim() && connectionReady(driver, conn);
    const grouped = useMemo(() => FAMILIES.map((f) => [f, DRIVERS.filter((d) => d.family === f)] as const), []);

    const nextButton = (label: string, onClick: () => void, enabled: boolean) => (
        <Button onClick={onClick} disabled={!enabled || busy} className="gap-2" data-testid="wizard-next">
            {busy && <Loader2 size={16} className="animate-spin" aria-hidden />} {label}
        </Button>
    );
    const backButton = idx > 0 && step !== 'done' && (
        <Button variant="ghost" onClick={back} disabled={busy} className="gap-2">
            <ArrowLeft size={16} aria-hidden /> {t('common.back')}
        </Button>
    );

    return (
        <div className="mx-auto max-w-5xl space-y-6">
            <PageHeader icon={Rocket} title={t('plantWizard.title')} description={t('plantWizard.subtitle')} />

            {/* Where we are: done steps ticked, the current one marked. */}
            <ol className="grid grid-cols-3 gap-2 sm:grid-cols-6" aria-label={t('plantWizard.progress')}>
                {WIZARD_STEPS.map((s, i) => (
                    <li key={s} aria-current={i === idx ? 'step' : undefined} className={cn(
                        'flex items-center gap-2 rounded-md border px-3 py-2 text-xs sm:text-sm',
                        i < idx && 'border-status-good/40 bg-status-good/10 text-status-good',
                        i === idx && 'border-primary bg-primary/5 font-semibold',
                        i > idx && 'text-muted-foreground',
                    )}>
                        {i < idx ? <CheckCircle2 size={16} aria-hidden /> : <span className="tabular-nums">{i + 1}</span>}
                        <span className="truncate">{t(`plantWizard.step_${s}`)}</span>
                    </li>
                ))}
            </ol>

            {step === 'site' && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><Factory size={18} aria-hidden /> {t('plantWizard.site_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.site_desc')}</CardDescription>
                    </CardHeader>
                    <CardContent className="space-y-4">
                        {!orgScoped && (
                            <div className="space-y-2">
                                <Label className="flex items-center gap-1.5"><Building2 size={16} aria-hidden /> {t('common.organization')}</Label>
                                {orgs.length > 0 && (
                                    <Select value={orgId ? String(orgId) : NEW} onValueChange={(v) => { setOrgId(v === NEW ? null : Number(v)); setSitePick(NEW); }}>
                                        <SelectTrigger aria-label={t('common.organization')}><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            {orgs.map((o) => <SelectItem key={o.id} value={String(o.id)}>{o.name}</SelectItem>)}
                                            <SelectItem value={NEW}>{t('setup.new_org')}</SelectItem>
                                        </SelectContent>
                                    </Select>
                                )}
                                {!orgId && <Input value={newOrgName} onChange={(e) => setNewOrgName(e.target.value)} placeholder={t('setup.org_ph')} aria-label={t('setup.org_ph')} />}
                                <p className="text-xs text-muted-foreground">{t('setup.org_hint')}</p>
                            </div>
                        )}
                        {sites.length > 0 && (
                            <div className="space-y-2">
                                <Label>{t('plantWizard.site_pick')}</Label>
                                <Select value={sitePick} onValueChange={setSitePick}>
                                    <SelectTrigger aria-label={t('plantWizard.site_pick')}><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value={NEW}>{t('plantWizard.site_new')}</SelectItem>
                                        {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                        )}
                        {sitePick === NEW && (
                            <div className="space-y-2">
                                <Label htmlFor="wiz-site-name">{t('setup.site')}</Label>
                                <Input id="wiz-site-name" value={siteName} onChange={(e) => setSiteName(e.target.value)} placeholder={t('sites.name_placeholder')} />
                                <p className="text-xs text-muted-foreground">{t('plantWizard.site_hint')}</p>
                            </div>
                        )}
                        <div className="flex justify-end">{nextButton(t('common.next'), () => void saveSite(), !!siteReady)}</div>
                    </CardContent>
                </Card>
            )}

            {step === 'area' && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><MapPin size={18} aria-hidden /> {t('plantWizard.area_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.area_desc', { site: site?.name })}</CardDescription>
                    </CardHeader>
                    <CardContent className="space-y-4">
                        {areas.length > 0 && (
                            <div className="space-y-2">
                                <Label>{t('plantWizard.area_pick')}</Label>
                                <Select value={areaPick} onValueChange={setAreaPick}>
                                    <SelectTrigger aria-label={t('plantWizard.area_pick')}><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value={NEW}>{t('plantWizard.area_new')}</SelectItem>
                                        {areas.map((a) => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                        )}
                        {areaPick === NEW && (
                            <div className="space-y-2">
                                <Label htmlFor="wiz-area-name">{t('setup.area')}</Label>
                                <Input id="wiz-area-name" value={areaName} onChange={(e) => setAreaName(e.target.value)} placeholder={t('areas.name_placeholder')} />
                                <p className="text-xs text-muted-foreground">{t('plantWizard.area_hint')}</p>
                            </div>
                        )}
                        <div className="flex justify-between gap-2">{backButton}<span />{nextButton(t('common.next'), () => void saveArea(), !!areaReady)}</div>
                    </CardContent>
                </Card>
            )}

            {step === 'gateway' && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><Cpu size={18} aria-hidden /> {t('plantWizard.gateway_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.gateway_desc', { area: area?.name })}</CardDescription>
                    </CardHeader>
                    <CardContent className="space-y-5">
                        <fieldset className="space-y-3">
                            <legend className="mb-2 text-sm font-medium">{t('plantWizard.driver_pick')}</legend>
                            {grouped.map(([family, drivers]) => (
                                <div key={family} className="space-y-1.5">
                                    <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">{t(`plantWizard.family_${family}`)}</p>
                                    <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                                        {drivers.map((d) => (
                                            <button key={d.type} type="button" onClick={() => pickDriver(d.type)} aria-pressed={driver === d.type}
                                                data-testid={`driver-${d.type}`}
                                                className={cn('rounded-md border p-2.5 text-left transition-colors',
                                                    driver === d.type ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'hover:bg-muted/50')}>
                                                <span className="block text-sm font-medium">{d.label}</span>
                                                <span className="block text-xs text-muted-foreground">{t(`driverCatalog.desc.${d.type}`)}</span>
                                                <span className="mt-1.5 flex flex-wrap gap-1">
                                                    {d.test && <StatusBadge tone="info" dot={false}>{t('plantWizard.badge_test')}</StatusBadge>}
                                                    {d.discovery && <StatusBadge tone="good" dot={false}>{t('plantWizard.badge_discovery')}</StatusBadge>}
                                                </span>
                                            </button>
                                        ))}
                                    </div>
                                </div>
                            ))}
                        </fieldset>

                        <div className="space-y-2">
                            <Label htmlFor="wiz-gw-name">{t('gatewaysPage.name')}</Label>
                            <Input id="wiz-gw-name" value={gwName} onChange={(e) => setGwName(e.target.value)} placeholder={t('setup.plc_name_ph')} />
                        </div>
                        <GatewayConnectionFields driver={driver} value={conn} onChange={(c) => { setConn(c); setTest(null); }} />

                        {!info?.test && (
                            <p className="rounded-md border bg-muted/40 p-3 text-xs text-muted-foreground">{t('plantWizard.no_test')}</p>
                        )}
                        {test && (
                            <div role="status" className={cn('flex gap-2 rounded-md border p-3 text-sm',
                                test.success ? 'border-status-good/30 bg-status-good/10' : 'border-status-warning/40 bg-status-warning/10')}>
                                {test.success
                                    ? <CheckCircle2 size={16} className="mt-0.5 shrink-0 text-status-good" aria-hidden />
                                    : <XCircle size={16} className="mt-0.5 shrink-0 text-status-warning" aria-hidden />}
                                <div>
                                    <p className="font-medium">{test.success ? t('setup.test_ok') : t('setup.test_fail')}</p>
                                    {test.message && <p className="mt-0.5 text-xs opacity-80">{test.message}</p>}
                                    {!test.success && <p className="mt-1 text-xs">{t('setup.test_fail_hint')}</p>}
                                </div>
                            </div>
                        )}

                        <div className="flex flex-wrap items-center justify-between gap-2">
                            {backButton}
                            <div className="flex flex-wrap gap-2">
                                {info?.test && (
                                    <Button variant="outline" onClick={() => void saveAndTest()} disabled={!gatewayReady || busy} className="gap-2">
                                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden />}
                                        {gateway && savedSig === sig ? t('setup.retest') : t('setup.connect')}
                                    </Button>
                                )}
                                {nextButton(info?.test && test && !test.success ? t('setup.continue_anyway') : t('plantWizard.save_next'), () => void gatewayNext(), gatewayReady)}
                            </div>
                        </div>
                    </CardContent>
                </Card>
            )}

            {step === 'tags' && gateway && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><Tags size={18} aria-hidden /> {t('setup.tags_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.tags_desc', { gateway: gateway.name })}</CardDescription>
                    </CardHeader>
                    <CardContent className="space-y-4">
                        <div className="grid gap-3 sm:grid-cols-3">
                            <button type="button" onClick={() => setImportOpen(true)} className="rounded-lg border p-4 text-left transition-colors hover:bg-muted/50">
                                <FileSpreadsheet className="mb-2 text-primary" aria-hidden />
                                <p className="font-medium">{t('plantWizard.tags_import')}</p>
                                <p className="text-xs text-muted-foreground">{t('setup.tags_import_desc')}</p>
                            </button>
                            {(scan || gateway.driver === 'OPC_UA') ? (
                                <button type="button" data-testid="wizard-discovery"
                                    onClick={() => (scan ? setDiscovery({ kind: scan, id: gateway.id, name: gateway.name }) : setBrowseOpen(true))}
                                    className="rounded-lg border p-4 text-left transition-colors hover:bg-muted/50">
                                    <ScanSearch className="mb-2 text-primary" aria-hidden />
                                    <p className="font-medium">{t('plantWizard.tags_discover')}</p>
                                    <p className="text-xs text-muted-foreground">{t(`plantWizard.discover_${scan ?? 'opcua'}`)}</p>
                                </button>
                            ) : (
                                <div className="rounded-lg border border-dashed p-4 text-left text-muted-foreground">
                                    <ScanSearch className="mb-2" aria-hidden />
                                    <p className="font-medium">{t('plantWizard.tags_discover')}</p>
                                    <p className="text-xs">{t('plantWizard.discover_none')}</p>
                                </div>
                            )}
                            <div className="space-y-2 rounded-lg border p-4">
                                <p className="flex items-center gap-2 font-medium"><Plus size={16} className="text-primary" aria-hidden /> {t('plantWizard.tags_manual')}</p>
                                <Input value={manual.code} onChange={(e) => setManual((m) => ({ ...m, code: e.target.value }))}
                                    placeholder={t('plantWizard.tag_code_ph')} aria-label={t('tagsPage.code')} className="font-mono" />
                                <Input value={manual.alias} onChange={(e) => setManual((m) => ({ ...m, alias: e.target.value }))}
                                    placeholder={t('plantWizard.tag_alias_ph')} aria-label={t('tagsPage.alias_label')} />
                                <div className="flex gap-2">
                                    <Select value={manual.data_type} onValueChange={(v) => setManual((m) => ({ ...m, data_type: v as CreateTagDto['data_type'] }))}>
                                        <SelectTrigger className="w-28" aria-label={t('tagsPage.data_type')}><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            {(['REAL', 'INT', 'DINT', 'BOOL', 'STRING'] as const).map((d) => <SelectItem key={d} value={d}>{d}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                    <Button variant="outline" onClick={() => void addManualTag()} disabled={!manual.code.trim() || busy} className="flex-1">{t('common.add')}</Button>
                                </div>
                            </div>
                        </div>
                        <p className="text-sm" role="status">
                            <StatusBadge tone={tagCount > 0 ? 'good' : 'neutral'}>{t('setup.tags_count', { count: tagCount })}</StatusBadge>
                        </p>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            {backButton}
                            {nextButton(tagCount > 0 ? t('common.next') : t('plantWizard.skip_for_now'), () => go('synoptic'), true)}
                        </div>
                        <TagImportDialog open={importOpen} onOpenChange={setImportOpen} gatewayId={gateway.id} driverType={gateway.driver} />
                        {browseOpen && (
                            <OpcUaBrowseDialog open onOpenChange={setBrowseOpen} gatewayId={gateway.id} onPick={(p) => void addBrowsedTag(p)} />
                        )}
                        <GatewayDiscoveryDialog target={discovery} onClose={() => { setDiscovery(null); void refetchTags(); }} />
                    </CardContent>
                </Card>
            )}

            {step === 'synoptic' && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><LayoutTemplate size={18} aria-hidden /> {t('plantWizard.synoptic_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.synoptic_desc')}</CardDescription>
                    </CardHeader>
                    <CardContent className="space-y-4">
                        <div className="grid gap-2 sm:grid-cols-2">
                            {SYNOPTIC_TEMPLATES.map((id) => (
                                <button key={id} type="button" onClick={() => setTemplate(id)} aria-pressed={template === id}
                                    className={cn('rounded-md border p-3 text-left text-xs transition-colors', template === id ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'hover:bg-muted/50')}>
                                    <p className="text-sm font-medium">{t(`synopticTemplates.${id}`)}</p>
                                    <p className="text-muted-foreground">{t(`synopticTemplates.${id}_desc`)}</p>
                                </button>
                            ))}
                        </div>
                        <div className="space-y-2">
                            <Label htmlFor="wiz-syn-name">{t('plantWizard.synoptic_name')}</Label>
                            <Input id="wiz-syn-name" value={synName} onChange={(e) => setSynName(e.target.value)} />
                            <p className="text-xs text-muted-foreground">{t('synopticTemplates.after')}</p>
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            {backButton}
                            <div className="flex flex-wrap gap-2">
                                <Button variant="outline" onClick={() => go('done')} disabled={busy}>{t('plantWizard.skip')}</Button>
                                {nextButton(t('plantWizard.synoptic_create'), () => void createSynoptic(), !!synName.trim())}
                            </div>
                        </div>
                    </CardContent>
                </Card>
            )}

            {step === 'done' && (
                <Card>
                    <CardHeader>
                        <CardTitle className="flex items-center gap-2"><PartyPopper size={18} aria-hidden /> {t('plantWizard.done_title')}</CardTitle>
                        <CardDescription>{t('plantWizard.done_desc', { site: site?.name, area: area?.name, gateway: gateway?.name, count: tagCount })}</CardDescription>
                    </CardHeader>
                    <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                        {([
                            gateway && [`/tags?gateway_id=${gateway.id}`, 'plantWizard.next_tags', 'plantWizard.next_tags_desc'],
                            ['/trend', 'setup.next_trend', 'plantWizard.next_trend_desc'],
                            synoptic ? [`/synoptics/${synoptic}/edit`, 'plantWizard.next_synoptic', 'plantWizard.next_synoptic_desc']
                                : ['/synoptics', 'setup.next_synoptic', 'plantWizard.next_synoptic_desc'],
                            gateway && [`/tags?gateway_id=${gateway.id}`, 'setup.next_alarms', 'plantWizard.next_alarms_desc'],
                            ['/gateways', 'plantWizard.next_gateways', 'plantWizard.next_gateways_desc'],
                            ['/', 'plantWizard.next_dashboard', 'plantWizard.next_dashboard_desc'],
                        ].filter(Boolean) as [string, string, string][]).map(([to, key, desc]) => (
                            <Link key={key} to={to} className="rounded-lg border p-4 transition-colors hover:bg-muted/50">
                                <p className="font-medium">{t(key)}</p>
                                <p className="text-xs text-muted-foreground">{t(desc)}</p>
                            </Link>
                        ))}
                        <Button variant="outline" className="sm:col-span-2 lg:col-span-3" onClick={() => {
                            setStep('gateway'); setGateway(null); setGwName(''); setSavedSig(''); setTest(null); setConn(defaultConnection(driver));
                        }}>
                            <Plus size={16} aria-hidden /> {t('plantWizard.another_gateway', { area: area?.name })}
                        </Button>
                    </CardContent>
                </Card>
            )}
        </div>
    );
}
