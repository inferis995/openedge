// Pieces the OT inventory pages share (docs/modules/OT_ASSETS.md): badges for the
// sources, exposure and severity, the inventory zones an assessment can
// take its zones from, the report download.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Layers } from '@/components/icons';
import { otApi, type Zone } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { StatusBadge } from '@/components/ui/status-badge';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { showApiError } from '@/lib/api-error-handler';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { confidenceTone, download, exposureTone } from '@/lib/otAssets';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';

export function SourceBadges({ sources, className }: { sources: string[]; className?: string }) {
    const { t } = useTranslation();
    return (
        <span className={cn('flex flex-wrap gap-1', className)}>
            {sources.map((s) => (
                <span key={s} className="rounded border px-1.5 py-0.5 text-xs text-muted-foreground" title={t(`ota.source_help.${s}`, { defaultValue: '' })}>
                    {t(`ota.source.${s}`, { defaultValue: s })}
                </span>
            ))}
        </span>
    );
}

export function ExposureBadge({ value }: { value: number }) {
    const { t, i18n } = useTranslation();
    if (!value) return <span className="text-xs text-muted-foreground">—</span>;
    return (
        <StatusBadge tone={exposureTone(value)}>
            <span className="tabular-nums" title={t('ota.exposure_help')}>{new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 0 }).format(value)}</span>
        </StatusBadge>
    );
}

export function SeverityBadge({ severity, score }: { severity: string; score: number | null }) {
    const { t, i18n } = useTranslation();
    return (
        <PriorityLabel level={severityPriority(severity)}>
            {t(`ota.severity.${severity}`)}{score != null ? ` ${new Intl.NumberFormat(i18n.language, { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(score)}` : ''}
        </PriorityLabel>
    );
}

export function ConfidenceBadge({ value }: { value: number }) {
    const { t } = useTranslation();
    return <StatusBadge tone={confidenceTone(value)} dot={false}><span title={t('ota.vuln.confidence_help')}>{value} %</span></StatusBadge>;
}

export function KevBadge() {
    const { t } = useTranslation();
    return <StatusBadge tone="critical"><span title={t('ota.kev_help')}>KEV</span></StatusBadge>;
}

/** The report of the inventory, vulnerabilities by zone, zones and conduits. */
export function ReportButton({ org }: { org: number }) {
    const { t, i18n } = useTranslation();
    const [busy, setBusy] = useState(false);
    const get = async (format: 'pdf' | 'xlsx', lang: string) => {
        setBusy(true);
        try {
            download(await otApi.report(org, lang, format), `ot-assets-${lang}.${format}`);
        } catch (e) {
            showApiError(e, t('ota.report_failed'));
        } finally {
            setBusy(false);
        }
    };
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm" disabled={busy}><Download className="mr-1 size-4" aria-hidden />{t('ota.report')}</Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuItem onClick={() => void get('pdf', lang)}>PDF</DropdownMenuItem>
                <DropdownMenuItem onClick={() => void get('xlsx', lang)}>Excel</DropdownMenuItem>
                <DropdownMenuItem onClick={() => void get('pdf', lang === 'it' ? 'en' : 'it')}>PDF ({lang === 'it' ? 'English' : 'italiano'})</DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/**
 * The inventory's zones an assessment's zones can be taken from (name,
 * SL-T and a reference to the zone): nothing is drawn when the
 * organization has no inventory zones or the module is off.
 */
export function InventoryZonePicker({ org, onPick, taken }: {
    org: number;
    onPick: (z: { name: string; sl_target: number; description: string; zone_ref: number }) => void;
    taken: number[];
}) {
    const { t } = useTranslation();
    const zones = useQuery({ queryKey: ['ota-zones-pick', org], queryFn: () => otApi.zones(org), retry: false, staleTime: 60_000 });
    const free = (zones.data ?? []).filter((z: Zone) => !taken.includes(z.id));
    if (zones.isError || !zones.data || zones.data.length === 0) return null;
    return (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-dashed p-2 text-sm">
            <Layers className="size-4 text-muted-foreground" aria-hidden />
            <span className="text-muted-foreground">{t('ota.pick_zones')}</span>
            {free.map((z) => (
                <Button key={z.id} type="button" size="sm" variant="outline"
                    onClick={() => onPick({ name: z.name, sl_target: z.sl_target, description: z.description, zone_ref: z.id })}>
                    {z.name} · SL {z.sl_target}
                </Button>
            ))}
            {free.length === 0 && <span className="text-xs text-muted-foreground">{t('ota.pick_zones_all')}</span>}
        </div>
    );
}
