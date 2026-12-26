import { useTranslation } from 'react-i18next';
import {
    AlignCenterHorizontal, AlignCenterVertical, AlignEndVertical, AlignHorizontalDistributeCenter, AlignLeft, AlignRight,
    AlignStartVertical, AlignVerticalDistributeCenter, Trash2, type IconType,
} from '@/components/icons';
import type { SynopticWidget } from '@/api/synoptics';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { ALIGN, DISTRIBUTE } from './arrange';
import { PropertySection } from './fields';

const ALIGN_TOOLS: [keyof typeof ALIGN, IconType][] = [
    ['left', AlignLeft], ['center_h', AlignCenterHorizontal], ['right', AlignRight],
    ['top', AlignStartVertical], ['center_v', AlignCenterVertical], ['bottom', AlignEndVertical],
];
const DISTRIBUTE_TOOLS: [keyof typeof DISTRIBUTE, IconType][] = [['h', AlignHorizontalDistributeCenter], ['v', AlignVerticalDistributeCenter]];

/** What can be done to several widgets together. */
export function SelectionTools({ selected, onArrange, onRemove }: {
    selected: SynopticWidget[];
    onArrange: (moved: SynopticWidget[]) => void;
    onRemove: () => void;
}) {
    const { t } = useTranslation();
    return (
        <>
            <div className="flex items-center justify-between gap-2 px-4 py-2">
                <h2 className="font-semibold">{t('synopticEditor.selected_count', { count: selected.length })}</h2>
                <IconButton size="sm" icon={Trash2} label={t('synopticEditor.delete_selected')} onClick={onRemove} />
            </div>
            <PropertySection title={t('synopticEditor.align')}>
                <div className="grid grid-cols-6 gap-1">
                    {ALIGN_TOOLS.map(([how, icon]) => (
                        <IconButton key={how} size="sm" variant="outline" className="w-full" icon={icon} label={t(`synopticEditor.align_${how}`)}
                            onClick={() => onArrange(ALIGN[how](selected))} />
                    ))}
                </div>
                <div className="grid gap-2">
                    {DISTRIBUTE_TOOLS.map(([how, Icon]) => (
                        <Button key={how} variant="outline" size="sm" disabled={selected.length < 3} onClick={() => onArrange(DISTRIBUTE[how](selected))}>
                            <Icon size={16} aria-hidden /> {t(`synopticEditor.distribute_${how}`)}
                        </Button>
                    ))}
                </div>
            </PropertySection>
        </>
    );
}
