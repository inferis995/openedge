// What stands beside the zone drawing (docs/modules/OT_ASSETS.md): the zone or
// the conduit picked, the assets without a zone; and the zones as a list, for
// a screen too small for the drawing.
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Trash2 } from '@/components/icons';
import type { AssessmentLink, AssessmentZone, Conduit, Diagram, DiagramAsset, Zone } from '@/api/otAssets';
import { ExposureBadge, KevBadge } from '@/components/ot/common';
import { LEVELS, zoneLevel, type Level } from '@/components/ot/zoneDrawing';
import type { Reached } from '@/components/ot/useSlReached';
import type { Selection } from '@/components/ot/ZoneDiagram';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { InfoTip } from '@/components/verticals/kit';
import { assetsOf, rulesText } from '@/lib/otAssets';
import { cn } from '@/lib/utils';

/** The level wanted and the level reached, in words. */
export function SlText({ target, reached }: { target: number; reached?: Reached }) {
    const { t } = useTranslation();
    if (!reached) return <span>{t('ota.sl.wanted_short', { target })}</span>;
    return <span className={cn(reached.level < target && 'text-status-warning')}>{t('ota.sl.of', { reached: reached.level, target })}</span>;
}

/** Who opens the connections, with the zones' names. */
export function ConduitDirection({ conduit: c }: { conduit: Conduit }) {
    const { t } = useTranslation();
    if (c.direction === 'both') return <>{t('ota.conduit.dir_both')}</>;
    const [from, to] = c.direction === 'a_to_b' ? [c.zone_a_name, c.zone_b_name] : [c.zone_b_name, c.zone_a_name];
    return <>{t('ota.conduit.dir_from_to', { from, to })}</>;
}

function PanelHead({ title, children, actions }: { title: string; children?: ReactNode; actions?: ReactNode }) {
    return (
        <div className="space-y-1 p-4">
            <div className="flex items-start justify-between gap-3">
                <h2 className="min-w-0 break-words text-lg font-semibold leading-snug">{title}</h2>
                {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
            </div>
            {children}
        </div>
    );
}

export function ZoneFacts({ zone, conduits, reached, writer, free, onSelect, onEdit, onDelete, onLink, onSync }: {
    zone: Zone;
    conduits: Conduit[];
    reached?: Reached;
    writer: boolean;
    /** The zones of the open assessments nobody took from the inventory yet. */
    free: AssessmentZone[];
    onSelect: (s: Selection) => void;
    onEdit: () => void;
    onDelete: () => void;
    onLink: (az: number, unlink: boolean) => void;
    onSync: (az: number, dir: 'to_assessment' | 'from_assessment') => void;
}) {
    const { t } = useTranslation();
    const own = conduits.filter((c) => c.zone_a === zone.id || c.zone_b === zone.id);
    const row = (l: AssessmentLink) => (
        <li key={l.zone_id} className="space-y-2 py-3 first:pt-0 last:pb-0">
            <div className="flex items-baseline justify-between gap-3">
                <span className="min-w-0"><Link className="font-medium text-primary hover:underline" to={`/assessments/${l.assessment_id}`}>{l.assessment_number}</Link>
                    <span className="block text-xs text-muted-foreground">{l.zone_name}{l.status === 'frozen' && `, ${t('ota.zone.frozen')}`}</span></span>
                {l.sl_target !== zone.sl_target
                    ? <StatusBadge tone="warning">{t('ota.zone.sl_differs', { sl: l.sl_target })}</StatusBadge>
                    : <span className="shrink-0 text-muted-foreground">SL {l.sl_target}</span>}
            </div>
            {writer && l.status !== 'frozen' && (
                <div className="flex flex-wrap items-center gap-2">
                    {l.sl_target !== zone.sl_target && <>
                        <Button size="sm" variant="outline" title={t('ota.zone.to_assessment_help')} onClick={() => onSync(l.zone_id, 'to_assessment')}>{t('ota.zone.to_assessment', { sl: zone.sl_target })}</Button>
                        <Button size="sm" variant="outline" onClick={() => onSync(l.zone_id, 'from_assessment')}>{t('ota.zone.from_assessment', { sl: l.sl_target })}</Button>
                    </>}
                    <Button size="sm" variant="ghost" className="first:-ml-3" onClick={() => onLink(l.zone_id, true)}>{t('ota.zone.unlink')}</Button>
                </div>
            )}
        </li>
    );
    return (
        <div className="divide-y text-sm">
            <PanelHead title={zone.name} actions={writer && <>
                <Button size="sm" variant="outline" onClick={onEdit}>{t('common.edit')}</Button>
                <MoreActions size="sm" actions={[{ id: 'delete', label: t('ota.zone.delete'), icon: Trash2, destructive: true, onSelect: onDelete }]} />
            </>}>
                {zone.description && <p className="text-muted-foreground">{zone.description}</p>}
            </PanelHead>
            <DetailList className="px-4 py-2">
                <DetailItem label={t('ota.sl.wanted')}>SL {zone.sl_target}<span className="block text-xs font-normal text-muted-foreground">{t(`ota.zone.sl.${zone.sl_target}`)}</span></DetailItem>
                <DetailItem label={t('ota.sl.reached')}>
                    {reached
                        ? <><span className={cn(reached.level < zone.sl_target && 'text-status-warning')}>SL {reached.level}</span><span className="block text-xs font-normal text-muted-foreground">{t('ota.sl.from', { number: reached.assessment })}</span></>
                        : <span className="font-normal text-muted-foreground">{t('ota.sl.not_assessed')}</span>}
                </DetailItem>
                <DetailItem label={t('ota.kpi.assets')}><Link className="text-primary hover:underline" to={`/ot/assets?zone=${zone.id}`}>{zone.assets}</Link></DetailItem>
                <DetailItem label={t('ota.vulns')}><span className="inline-flex items-center gap-2">{zone.kev > 0 && <KevBadge />}{zone.vulnerabilities}</span></DetailItem>
                <DetailItem label={t('ota.vuln.max_exposure')}><ExposureBadge value={zone.max_exposure} /></DetailItem>
                <DetailItem label={t('ota.finding.title')}><span className={cn(zone.findings > 0 && 'text-status-critical')}>{zone.findings}</span></DetailItem>
            </DetailList>
            <section className="space-y-2 p-4">
                <h3 className="font-semibold">{t('ota.conduit.list')}</h3>
                {own.length === 0 ? <p className="text-muted-foreground">{t('ota.zone.no_conduits')}</p> : (
                    <ul className="-mx-2">{own.map((c) => (
                        <li key={c.id}>
                            <button type="button" onClick={() => onSelect({ conduit: c.id })} className="flex w-full items-center justify-between gap-3 rounded-md px-2 py-1.5 text-left hover:bg-accent">
                                <span className="min-w-0"><span className="block">{c.zone_a === zone.id ? c.zone_b_name : c.zone_a_name}</span>
                                    <span className="block break-words text-xs text-muted-foreground">{rulesText(c.rules, t('ota.any'))}</span></span>
                                <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                            </button>
                        </li>
                    ))}</ul>
                )}
            </section>
            <section className="space-y-2 p-4">
                <div className="flex items-center gap-1"><h3 className="font-semibold">{t('ota.zone.assessments')}</h3><InfoTip label={t('ota.zone.assessments_help_label')} className="-my-1">{t('ota.zone.assessments_help')}</InfoTip></div>
                {zone.assessments.length === 0 ? <p className="text-muted-foreground">{t('ota.zone.no_assessment')}</p> : <ul className="divide-y">{zone.assessments.map(row)}</ul>}
                {writer && free.length > 0 && (
                    <NativeSelect aria-label={t('ota.zone.link')} className="w-full" value="" onChange={(e) => e.target.value && onLink(Number(e.target.value), false)}>
                        <option value="">{t('ota.zone.link')}</option>
                        {free.map((x) => <option key={x.id} value={x.id}>{x.assessment_number}, {x.name} (SL {x.sl_target})</option>)}
                    </NativeSelect>
                )}
            </section>
        </div>
    );
}

export function ConduitFacts({ conduit, writer, onSelect, onEdit, onDelete }: {
    conduit: Conduit; writer: boolean; onSelect: (s: Selection) => void; onEdit: () => void; onDelete: () => void;
}) {
    const { t } = useTranslation();
    const both = `${conduit.zone_a_name}, ${conduit.zone_b_name}`;
    const zone = (id: number, name: string) => <button type="button" className="text-right text-primary hover:underline" onClick={() => onSelect({ zone: id })}>{name}</button>;
    return (
        <div className="divide-y text-sm">
            <PanelHead title={conduit.name || t('ota.conduit.one')} actions={writer && <>
                <Button size="sm" variant="outline" onClick={onEdit}>{t('common.edit')}</Button>
                <MoreActions size="sm" actions={[{ id: 'delete', label: t('ota.conduit.delete'), icon: Trash2, destructive: true, onSelect: onDelete }]} />
            </>}>
                <p className="text-muted-foreground">{both}</p>
            </PanelHead>
            <DetailList className="px-4 py-2">
                <DetailItem label={t('ota.conduit.zone_a')}>{zone(conduit.zone_a, conduit.zone_a_name)}</DetailItem>
                <DetailItem label={t('ota.conduit.zone_b')}>{zone(conduit.zone_b, conduit.zone_b_name)}</DetailItem>
                <DetailItem label={t('ota.conduit.direction')}><ConduitDirection conduit={conduit} /></DetailItem>
                <DetailItem label={t('ota.conduit.rules')}>{rulesText(conduit.rules, t('ota.any'))}</DetailItem>
                <DetailItem label={t('ota.conduit.enforced_by')}>{conduit.enforced_by_asset_id
                    ? <Link className="text-primary hover:underline" to={`/ot/assets/${conduit.enforced_by_asset_id}`}>{conduit.enforced_by_name}</Link>
                    : <span className="font-normal text-muted-foreground">–</span>}</DetailItem>
                <DetailItem label={t('ota.sl.wanted')}>{conduit.sl_target ? `SL ${conduit.sl_target}` : <span className="font-normal text-muted-foreground">–</span>}</DetailItem>
                <DetailItem label={t('ota.finding.title')}><span className={cn(conduit.findings > 0 && 'text-status-critical')}>{conduit.findings}</span></DetailItem>
            </DetailList>
        </div>
    );
}

/** What is left to put right, when nothing is picked: where the zones fall short of the standard. */
export function ZonesToFix({ diagram, reached, loading, flows }: { diagram: Diagram; reached: Record<number, Reached>; loading: boolean; flows: number }) {
    const { t } = useTranslation();
    const below = diagram.zones.filter((z) => reached[z.id] && reached[z.id].level < z.sl_target).length;
    const kev = diagram.assets.filter((a) => a.kev).length;
    const figure = (n: number, tone: string) => <span className={cn(n > 0 && tone)}>{n}</span>;
    return (
        <section className="border-b p-4 pb-2 text-sm">
            <h2 className="font-semibold">{t('ota.fix.title')}</h2>
            <DetailList className="mt-1">
                <DetailItem label={t('ota.finding.title')}>{figure(flows, 'text-status-critical')}</DetailItem>
                <DetailItem label={t('ota.fix.kev')}>{figure(kev, 'text-status-critical')}</DetailItem>
                <DetailItem label={t('ota.fix.below')}>{!loading && figure(below, 'text-status-warning')}</DetailItem>
                <DetailItem label={t('ota.fix.not_assessed')}>{!loading && figure(diagram.zones.filter((z) => !reached[z.id]).length, '')}</DetailItem>
            </DetailList>
        </section>
    );
}

/** The assets nobody put in a zone: dragged onto the drawing, or sent from their menu. */
export function UnzonedAssets({ diagram, writer, onMoveAsset }: { diagram: Diagram; writer: boolean; onMoveAsset: (asset: number, zone: number) => void }) {
    const { t } = useTranslation();
    const list = assetsOf(diagram.assets, null);
    const role = (a: DiagramAsset) => <span className="shrink-0 text-xs text-muted-foreground">{t(`ota.role_short.${a.role}`, { defaultValue: '' })}</span>;
    return (
        <section className="p-4 text-sm" aria-label={t('ota.diagram.tray')}>
            <div className="flex items-baseline justify-between gap-2"><h2 className="font-semibold">{t('ota.diagram.tray')}</h2><span className="text-muted-foreground">{list.length}</span></div>
            <p className="mt-1 text-muted-foreground">{list.length === 0 ? t('ota.diagram.tray_empty') : writer ? <>{t('ota.diagram.tray_help')} <span className="max-md:hidden">{t('ota.diagram.tray_drag')}</span></> : t('ota.diagram.tray_help_ro')}</p>
            {list.length > 0 && (
                <ul className="mt-3 max-h-[50vh] divide-y overflow-y-auto border-y">
                    {list.map((a) => (
                        <li key={a.id} draggable={writer} title={a.ip} onDragStart={(e) => e.dataTransfer.setData('text/ot-asset', String(a.id))}
                            className={cn('flex min-h-10 items-center gap-2', writer && 'cursor-grab')}>
                            <span className="min-w-0 flex-1 truncate">{a.name}</span>{role(a)}
                            {writer && diagram.zones.length > 0 && (
                                <DropdownMenu>
                                    <DropdownMenuTrigger asChild><Button size="sm" variant="ghost">{t('ota.diagram.put')}</Button></DropdownMenuTrigger>
                                    <DropdownMenuContent align="end" className="max-h-80 overflow-y-auto">
                                        <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">{t('ota.diagram.put_in', { name: a.name })}</DropdownMenuLabel>
                                        {diagram.zones.map((z) => <DropdownMenuItem key={z.id} onSelect={() => onMoveAsset(a.id, z.id)}>{z.name}</DropdownMenuItem>)}
                                    </DropdownMenuContent>
                                </DropdownMenu>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}

/** The drawing as a list, the levels from the top down: for a phone. */
export function ZoneList({ diagram, reached, onSelect }: { diagram: Diagram; reached: Record<number, Reached>; onSelect: (s: Selection) => void }) {
    const { t } = useTranslation();
    const rows = diagram.zones.map((z) => {
        const assets = assetsOf(diagram.assets, z.id);
        return { z, assets, level: zoneLevel(z.name, assets) as Level };
    });
    return (
        <div className="space-y-4">
            {LEVELS.filter((l) => rows.some((r) => r.level === l)).map((l) => (
                <section key={l} className="space-y-1.5">
                    <h2 className="flex items-baseline gap-2 text-sm font-semibold">
                        {t(l === 'none' ? 'ota.level.unknown' : 'ota.level.n', { level: l })}
                        <span className="font-normal text-muted-foreground">{t(`ota.level.${l.replace('.', '_')}`)}</span>
                    </h2>
                    <ul className="divide-y rounded-lg border bg-card">
                        {rows.filter((r) => r.level === l).map(({ z, assets }) => {
                            const out = diagram.conduits.filter((c) => c.zone_a === z.id || c.zone_b === z.id).map((c) => (c.zone_a === z.id ? c.zone_b_name : c.zone_a_name));
                            return (
                                <li key={z.id}>
                                    <button type="button" className="flex w-full items-center gap-3 p-4 text-left" onClick={() => onSelect({ zone: z.id })}>
                                        <span className="min-w-0 flex-1 space-y-1">
                                            <span className="flex items-baseline justify-between gap-3">
                                                <span className="min-w-0 font-semibold">{z.name}</span>
                                                <span className="shrink-0 text-sm font-medium"><SlText target={z.sl_target} reached={reached[z.id]} /></span>
                                            </span>
                                            <span className="block text-sm text-muted-foreground">{t('ota.diagram.assets', { count: assets.length })}{out.length > 0 && `, ${t('ota.zone.towards', { zones: out.join(', ') })}`}</span>
                                            {(z.findings > 0 || z.kev > 0 || z.vulnerabilities > 0) && (
                                                <span className="flex flex-wrap items-center gap-2 pt-0.5">
                                                    {z.kev > 0 && <KevBadge />}
                                                    {z.findings > 0 && <StatusBadge tone="critical">{t('ota.diagram.findings', { count: z.findings })}</StatusBadge>}
                                                    {z.vulnerabilities > 0 && <span className="text-xs text-muted-foreground">{t('ota.diagram.vulns', { count: z.vulnerabilities })}</span>}
                                                </span>
                                            )}
                                        </span>
                                        <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden />
                                    </button>
                                </li>
                            );
                        })}
                    </ul>
                </section>
            ))}
        </div>
    );
}
