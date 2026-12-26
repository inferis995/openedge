import { useTranslation } from 'react-i18next';
import type { Synoptic } from '@/api/synoptics';
import { ColorField, NumberField, Pair, PropertySection, TextField } from './fields';

/** The bounds of a page's size, the same the API enforces. */
const size = (v: number | undefined, current: number) => Math.min(10000, Math.max(100, Math.round(v ?? current)));

/** The page itself, while nothing on it is selected. */
export function PageProperties({ synoptic, onChange }: { synoptic: Synoptic; onChange: (patch: Partial<Synoptic>) => void }) {
    const { t } = useTranslation();
    return (
        <>
            <p className="px-4 py-3 text-sm text-muted-foreground">{t('synopticEditor.select_hint')}</p>
            <PropertySection title={t('synopticEditor.section_page')}>
                <TextField label={t('synopticEditor.page_name')} value={synoptic.name} onChange={(name) => onChange({ name })} />
                <ColorField label={t('synopticEditor.background')} value={synoptic.background_color} onChange={(background_color) => onChange({ background_color })} />
                <Pair>
                    <NumberField label={t('synopticEditor.width')} onLeave value={synoptic.canvas_w} onChange={(v) => onChange({ canvas_w: size(v, synoptic.canvas_w) })} />
                    <NumberField label={t('synopticEditor.height')} onLeave value={synoptic.canvas_h} onChange={(v) => onChange({ canvas_h: size(v, synoptic.canvas_h) })} />
                </Pair>
            </PropertySection>
        </>
    );
}
