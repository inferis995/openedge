import { useTranslation } from 'react-i18next';
import { Code, Image, type IconType } from '@/components/icons';
import type { SynopticWidget } from '@/api/synoptics';
import { SynopticWidgetView } from '../SynopticWidget';
import { WIDGET_CATALOG, WIDGET_GROUPS, type WidgetCatalogEntry } from '../widgetCatalog';

const BOX = { w: 64, h: 40 };

/** These two are empty until a file is chosen: nothing to draw yet. */
const EMPTY: Partial<Record<SynopticWidget['type'], IconType>> = { html: Code, image: Image };

/** One thing to draw: its own drawing, small, and its name. */
function Tile({ entry, onAdd }: { entry: WidgetCatalogEntry; onAdd: () => void }) {
    const { t } = useTranslation();
    const { type, defaultW: w, defaultH: h } = entry;
    const scale = Math.min(BOX.w / w, BOX.h / h);
    const Empty = EMPTY[type];
    return (
        // The button lies over the drawing: some drawings are buttons
        // themselves, and one inside the other took the click.
        <div className="relative flex w-24 shrink-0 flex-col items-center gap-1 rounded-md px-1 py-2 hover:bg-accent focus-within:bg-accent lg:w-auto">
            <div aria-hidden inert className="flex items-center justify-center" style={{ width: BOX.w, height: BOX.h }}>
                {Empty ? <Empty size={24} className="text-muted-foreground" /> : (
                    <div className="shrink-0" style={{ width: w, height: h, transform: `scale(${scale})` }}>
                        <SynopticWidgetView preview widget={{ id: 'preview', type, x: 0, y: 0, w, h, label: type === 'label' ? 'Abc' : '', config: { min: 0, max: 100 } }} />
                    </div>
                )}
            </div>
            <span aria-hidden className="line-clamp-2 text-center text-xs leading-tight">{t(entry.label)}</span>
            <button type="button" aria-label={t(entry.label)} title={t(entry.label)}
                onClick={(e) => {
                    // The new widget is selected: after a click of the mouse the
                    // arrows and Delete are for it, not for this button.
                    if (e.detail > 0) e.currentTarget.blur();
                    onAdd();
                }}
                className="absolute inset-0 rounded-md focus-visible:outline-2 focus-visible:outline-ring" />
        </div>
    );
}

/** What can be put on the page, by kind: a column on a desktop, a strip on a phone. */
export function WidgetPalette({ onAdd }: { onAdd: (type: SynopticWidget['type']) => void }) {
    const { t } = useTranslation();
    return (
        <div className="flex gap-4 overflow-x-auto p-2 lg:block lg:space-y-4 lg:overflow-visible lg:p-3">
            {WIDGET_GROUPS.map((group) => (
                <section key={group} className="shrink-0">
                    <h3 className="px-1 pb-1 text-xs text-muted-foreground">{t(`synopticEditor.group_${group}`)}</h3>
                    <div className="flex lg:grid lg:grid-cols-2">
                        {WIDGET_CATALOG.filter((c) => c.group === group).map((c) => <Tile key={c.type} entry={c} onAdd={() => onAdd(c.type)} />)}
                    </div>
                </section>
            ))}
        </div>
    );
}
