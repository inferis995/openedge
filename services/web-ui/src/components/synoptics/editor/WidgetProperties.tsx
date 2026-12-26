import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Copy, Lock, Plus, Trash2, Unlock, X } from '@/components/icons';
import type { SynopticWidget } from '@/api/synoptics';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import type { TagWithHierarchy } from '@/types/trend';
import { PLANT_HEX, defaultColor } from '../plantColors';
import { WIDGET_CATALOG } from '../widgetCatalog';
import { CheckField, ChoiceField, ColorField, FileButton, NumberField, NumberListField, Pair, PropertyField, PropertySection, Swatch, TextField } from './fields';
import { HtmlProperties } from './HtmlProperties';
import { TagPicker } from './TagPicker';

type Type = SynopticWidget['type'];
type Config = NonNullable<SynopticWidget['config']>;

const isOneOf = (type: Type, ...types: Type[]) => types.includes(type);
/** On or off: the state comes from the value of the tag. */
const isBinary = (type: Type) => isOneOf(type, 'indicator', 'pump', 'valve', 'motor', 'button', 'fan', 'conveyor', 'mixer', 'compressor', 'heater', 'lighting');
const hasRange = (type: Type) => isOneOf(type, 'gauge', 'tank', 'silo', 'bargraph');
const hasColor = (type: Type) => isBinary(type) || isOneOf(type, 'label', 'pipe', 'bargraph', 'clock');

/** Everything that can be set on the selected widget, in groups that ask the same question. */
export function WidgetProperties({ widget, tags, areaId, pages, gridStep, onBind, onPatch, onConfig, onDuplicate, onLock, onRemove, onBackward, onForward }: {
    widget: SynopticWidget;
    tags: TagWithHierarchy[];
    areaId: number | null;
    /** The other pages a button can open. */
    pages: { id: number; name: string }[];
    gridStep: number;
    onBind: (tagId: string) => void;
    onPatch: (patch: Partial<SynopticWidget>) => void;
    onConfig: (patch: Record<string, unknown>) => void;
    onDuplicate: () => void;
    onLock: () => void;
    onRemove: () => void;
    onBackward: () => void;
    onForward: () => void;
}) {
    const { t } = useTranslation();
    const tr = (key: string, options: Record<string, unknown> = {}) => t(`synopticEditor.${key}`, options);
    const { type } = widget;
    const c: Config = widget.config ?? {};
    const needsTag = WIDGET_CATALOG.find((w) => w.type === type)?.needsTag ?? false;

    const check = (key: keyof Config, label: string) => (
        <CheckField label={tr(label)} checked={!!c[key]} onChange={(v) => onConfig({ [key]: v })} />
    );
    const choice = (key: keyof Config, label: string, fallback: string, options: [string, string][]) => (
        <ChoiceField label={tr(label)} value={String(c[key] ?? fallback)} onChange={(v) => onConfig({ [key]: v })}
            options={options.map(([value, name]) => ({ value, label: tr(name) }))} />
    );
    const color = (key: keyof Config, label: string, fallback: string) => (
        <ColorField label={tr(label)} value={String(c[key] ?? fallback)} onChange={(v) => onConfig({ [key]: v })} />
    );
    const textSize = (fallback: number) => (
        <NumberField label={tr('font_size_px')} value={c.fontSize ?? fallback} onChange={(v) => onConfig({ fontSize: Math.trunc(v ?? 0) || fallback })} />
    );
    const tag = (key: 'tagSecondary' | 'tagPosition' | 'tagFlow' | 'tagBinding', label: string, hint?: string) => (
        <TagPicker label={label} hint={hint} tags={tags} value={c[key] != null ? String(c[key]) : 'none'}
            onChange={(v) => onConfig({ [key]: v === 'none' ? undefined : Number(v) })} />
    );

    const bands = c.colorBands ?? [];
    const patchBand = (i: number, patch: Partial<{ above: number; color: string }>) =>
        onConfig({ colorBands: bands.map((b, j) => (j === i ? { ...b, ...patch } : b)) });

    const showsData = needsTag || isOneOf(type, 'duct', 'label') || (type === 'pipe' && !!c.flowEnabled);

    return (
        <div>
            <div className="flex items-center justify-between gap-2 px-4 py-2">
                <h2 className="min-w-0 truncate font-semibold">{t(`synopticWidget.type_${type}`)}</h2>
                <div className="flex shrink-0">
                    <IconButton size="sm" icon={Copy} label={tr('duplicate')} onClick={onDuplicate} />
                    <IconButton size="sm" icon={widget.locked ? Unlock : Lock} label={tr(widget.locked ? 'unlock' : 'lock')} onClick={onLock} />
                    <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={onRemove} />
                </div>
            </div>

            {showsData && (
                <PropertySection title={tr('section_data')}>
                    {needsTag && (
                        <TagPicker label="Tag" tags={tags} areaId={areaId} value={widget.tagId != null ? String(widget.tagId) : 'none'} onChange={onBind} />
                    )}
                    {type === 'value' && (
                        <Pair>
                            <TextField label={tr('unit')} value={String(c.unit ?? '')} onChange={(v) => onConfig({ unit: v })} />
                            <NumberField label={tr('decimals')} value={c.decimals ?? 1} min={0} max={10} step={1}
                                onChange={(v) => onConfig({ decimals: Math.min(10, Math.max(0, Math.trunc(v ?? 0))) })} />
                        </Pair>
                    )}
                    {type === 'setpoint' && (
                        <Pair>
                            <TextField label={tr('unit')} value={c.unit ?? ''} placeholder={tr('unit_placeholder')} onChange={(v) => onConfig({ unit: v })} />
                            <NumberField label={tr('decimals')} value={c.decimals ?? 2} min={0} max={6} step={1}
                                onChange={(v) => onConfig({ decimals: Math.min(6, Math.max(0, Math.trunc(v ?? 2))) })} />
                        </Pair>
                    )}
                    {hasRange(type) && (
                        <Pair>
                            <NumberField label={tr('range_min')} value={c.min ?? 0} onChange={(v) => onConfig({ min: v })} />
                            <NumberField label={tr('range_max')} value={c.max ?? 100} onChange={(v) => onConfig({ max: v })} />
                        </Pair>
                    )}
                    {isBinary(type) && <NumberField label={tr('on_value')} value={c.onValue ?? 1} onChange={(v) => onConfig({ onValue: v })} />}
                    {isOneOf(type, 'lighting', 'conveyor') && (
                        <Pair>
                            <NumberListField label={tr('warn_values')} value={c.warnValues} placeholder={type === 'lighting' ? '2' : undefined}
                                onChange={(v) => onConfig({ warnValues: v })} />
                            <NumberListField label={tr('fault_values')} value={c.faultValues} placeholder={type === 'lighting' ? '3' : undefined}
                                onChange={(v) => onConfig({ faultValues: v })} />
                        </Pair>
                    )}
                    {type === 'value' && (
                        <>
                            {tag('tagSecondary', tr('secondary_tag'))}
                            <Pair>
                                <TextField label={tr('prefix')} value={String(c.prefix ?? '')} onChange={(v) => onConfig({ prefix: v || undefined })} />
                                <TextField label={tr('no_data_text')} value={String(c.noDataText ?? '')} placeholder="–" onChange={(v) => onConfig({ noDataText: v || undefined })} />
                            </Pair>
                        </>
                    )}
                    {type === 'valve' && tag('tagPosition', tr('position_tag'))}
                    {isOneOf(type, 'damper', 'coil') && tag('tagPosition', tr('position_tag'), tr('position_hint'))}
                    {isOneOf(type, 'duct', 'pipe') && tag('tagFlow', tr('flow_tag'))}
                    {type === 'label' && tag('tagBinding', tr('label_tag', { placeholder: '{{value}}' }))}
                </PropertySection>
            )}

            {type === 'html' && <HtmlProperties widget={widget} tags={tags} areaId={areaId} onConfig={onConfig} />}

            {isOneOf(type, 'button', 'setpoint') && (
                <PropertySection title={tr('section_command')}>
                    {type === 'button' ? (
                        <>
                            <Pair>
                                <NumberField label={tr('value_on')} value={c.writeValue ?? 1} onChange={(v) => onConfig({ writeValue: v })} />
                                <NumberField label={tr('value_off')} value={c.writeOffValue ?? 0} onChange={(v) => onConfig({ writeOffValue: v })} />
                            </Pair>
                            {check('momentary', 'momentary')}
                            {check('requireConfirm', 'require_confirm')}
                            <TextField label={tr('confirm_text')} value={String(c.confirmText ?? '')} placeholder={t('synopticWidget.confirm_default')}
                                onChange={(v) => onConfig({ confirmText: v || undefined })} />
                            <ChoiceField label={tr('navigate_to')} value={String(c.navigateSynopticId ?? 'none')}
                                onChange={(v) => onConfig({ navigateSynopticId: v === 'none' ? undefined : Number(v) })}
                                options={[{ value: 'none', label: tr('navigate_none') }, ...pages.map((p) => ({ value: String(p.id), label: p.name }))]} />
                        </>
                    ) : (
                        <>
                            <Pair>
                                <NumberField label={tr('range_min')} optional placeholder="–" value={c.spMin} onChange={(v) => onConfig({ spMin: v })} />
                                <NumberField label={tr('range_max')} optional placeholder="–" value={c.spMax} onChange={(v) => onConfig({ spMax: v })} />
                            </Pair>
                            <NumberField label={tr('sp_step')} optional min={0} placeholder="1" value={c.spStep} onChange={(v) => onConfig({ spStep: v })} />
                            {check('confirmWrite', 'confirm_write')}
                        </>
                    )}
                </PropertySection>
            )}

            <PropertySection title={tr('section_look')}>
                <TextField label={tr('label')} value={widget.label || ''} onChange={(v) => onPatch({ label: v })} />

                {isOneOf(type, 'value', 'clock', 'setpoint') && textSize(22)}
                {type === 'label' && (
                    <>
                        <Pair>
                            {textSize(16)}
                            {choice('textAlign', 'text_align', 'center', [['left', 'align_left'], ['center', 'text_center'], ['right', 'align_right']])}
                        </Pair>
                        <Pair>{check('bold', 'bold')}{check('italic', 'italic')}</Pair>
                    </>
                )}
                {type === 'value' && check('showTimestamp', 'show_timestamp')}
                {type === 'gauge' && (
                    <>
                        <NumberField label={tr('arc_width')} value={c.arcWidth ?? 9} min={1} onChange={(v) => onConfig({ arcWidth: Math.trunc(v ?? 0) || 9 })} />
                        <div>{check('showTicks', 'show_ticks')}{check('showMinMax', 'show_minmax')}{check('showUnit', 'show_unit')}</div>
                    </>
                )}
                {type === 'bargraph' && <div>{check('vertical', 'vertical')}{check('showBarValue', 'show_bar_value')}</div>}
                {type === 'tank' && (
                    <>
                        {choice('tankOrientation', 'orientation', 'vertical', [['vertical', 'vertical'], ['horizontal', 'horizontal']])}
                        <div>{check('showPercentage', 'show_pct')}{check('showValue', 'show_eu_value')}</div>
                    </>
                )}
                {isOneOf(type, 'pump', 'motor', 'fan', 'conveyor', 'mixer', 'compressor', 'heater', 'lighting', 'filter', 'recovery', 'humidifier', 'chiller', 'boiler')
                    && check('showStatus', 'show_status')}
                {type === 'pump' && choice('spinSpeed', 'spin_speed', 'normal', [['slow', 'speed_slow'], ['normal', 'speed_normal'], ['fast', 'speed_fast']])}
                {type === 'valve' && choice('valveType', 'valve_type', 'butterfly', [['butterfly', 'valve_butterfly'], ['gate', 'valve_gate'], ['ball', 'valve_ball']])}
                {type === 'coil' && choice('coilType', 'coil_type', 'heating', [['heating', 'coil_heating'], ['cooling', 'coil_cooling']])}
                {isOneOf(type, 'valve', 'damper', 'coil') && check('showPosition', 'show_position')}
                {type === 'duct' && choice('ductType', 'duct_type', 'supply', [['supply', 'duct_supply'], ['extract', 'duct_extract']])}
                {type === 'pipe' && (
                    <>
                        <Pair>
                            {choice('pipeShape', 'shape', 'straight', [['straight', 'pipe_straight'], ['corner', 'pipe_corner'], ['tee', 'pipe_tee'], ['cross', 'pipe_cross']])}
                            <NumberField label={tr('pipe_width')} value={c.strokeWidth ?? 20} min={1} onChange={(v) => onConfig({ strokeWidth: Math.trunc(v ?? 0) || 20 })} />
                        </Pair>
                        {check('flowEnabled', 'flow_enabled')}
                        {!!c.flowEnabled && (
                            <Pair>
                                {choice('flowDirection', 'flow_direction', 'right', [['right', 'dir_right'], ['left', 'dir_left'], ['down', 'dir_down'], ['up', 'dir_up']])}
                                {color('flowColor', 'flow_color', PLANT_HEX.flow)}
                            </Pair>
                        )}
                    </>
                )}
                {type === 'button' && (
                    <Pair>
                        {choice('buttonShape', 'shape', 'rounded', [['rounded', 'shape_rounded'], ['rect', 'shape_rect'], ['circle', 'shape_circle']])}
                        <ChoiceField label={tr('icon')} value={String(c.buttonIcon ?? '')} onChange={(v) => onConfig({ buttonIcon: v || undefined })}
                            options={[['', 'icon_none'], ['play', 'icon_play'], ['stop', 'icon_stop'], ['power', 'icon_power'], ['reset', 'icon_reset']].map(([value, name]) => ({ value, label: tr(name) }))} />
                    </Pair>
                )}
                {type === 'image' && (
                    <>
                        <PropertyField label={tr('image')}>
                            <div className="flex gap-1">
                                <div className="flex-1">
                                    <FileButton accept="image/*" label={tr(c.imageUrl ? 'image_replace' : 'image_choose')} onFile={(file) => {
                                        const reader = new FileReader();
                                        reader.onload = (ev) => onConfig({ imageUrl: ev.target?.result as string });
                                        reader.readAsDataURL(file);
                                    }} />
                                </div>
                                {c.imageUrl && <IconButton size="sm" icon={X} label={tr('image_remove')} onClick={() => onConfig({ imageUrl: undefined })} />}
                            </div>
                        </PropertyField>
                        {/* A picture from a file is in the drawing itself: its
                            address is the whole file, nothing to read or edit. */}
                        {!String(c.imageUrl ?? '').startsWith('data:') && (
                            <TextField label={tr('image_url')} placeholder="https://…" value={String(c.imageUrl ?? '')} onChange={(v) => onConfig({ imageUrl: v || undefined })} />
                        )}
                        <Pair>
                            {choice('imageObjectFit', 'image_fit', 'fill', [['fill', 'fit_fill'], ['contain', 'fit_contain'], ['cover', 'fit_cover']])}
                            <NumberField label={tr('opacity')} value={c.opacity ?? 100} min={0} max={100} onChange={(v) => onConfig({ opacity: Math.trunc(v ?? 0) || 100 })} />
                        </Pair>
                    </>
                )}
                {type === 'clock' && (
                    <>
                        {choice('clockFormat', 'clock_format', '24h', [['24h', 'clock_24h'], ['12h', 'clock_12h']])}
                        <CheckField label={tr('show_date')} checked={c.showDate !== false} onChange={(v) => onConfig({ showDate: v })} />
                    </>
                )}

                {hasColor(type) && color('color', type === 'clock' ? 'text_color' : 'color', defaultColor(type))}
                {isBinary(type) && <Pair>{color('colorOn', 'color_on', PLANT_HEX.running)}{color('colorOff', 'color_off', PLANT_HEX.idle)}</Pair>}
                {type === 'value' && color('bgColor', 'background', PLANT_HEX.plate)}
                {type === 'label' && color('labelBgColor', 'background', PLANT_HEX.plate)}
            </PropertySection>

            {needsTag && (
                <PropertySection title={tr('section_alarms')}>
                    {isOneOf(type, 'value', 'indicator', 'gauge') && (
                        <Pair>
                            <NumberField label={tr('warn_above')} optional value={c.warnAbove} onChange={(v) => onConfig({ warnAbove: v })} />
                            <NumberField label={tr('crit_above')} optional value={c.critAbove} onChange={(v) => onConfig({ critAbove: v })} />
                        </Pair>
                    )}
                    {check('blinkOnAlarm', 'blink_alarm')}
                    {(type === 'value' || hasRange(type)) && (
                        <div className="space-y-2">
                            <div className="flex items-center justify-between gap-2">
                                <span className="text-xs text-muted-foreground">{tr('color_bands')}</span>
                                <Button variant="ghost" size="sm" className="h-7" onClick={() => onConfig({ colorBands: [...bands, { above: 0, color: PLANT_HEX.running }] })}>
                                    <Plus size={16} aria-hidden /> {t('common.add')}
                                </Button>
                            </div>
                            {bands.map((band, i) => (
                                <div key={i} className="flex items-center gap-2">
                                    <Swatch value={band.color} label={tr('color')} onChange={(v) => patchBand(i, { color: v })} className="size-8 rounded-md border border-input max-sm:size-11" />
                                    <div className="flex-1"><BandLimit value={band.above} label={tr('band_from')} onChange={(v) => patchBand(i, { above: v })} /></div>
                                    <IconButton size="sm" icon={X} label={t('common.delete')} onClick={() => onConfig({ colorBands: bands.filter((_, j) => j !== i) })} />
                                </div>
                            ))}
                            {bands.length > 0 && <p className="text-xs text-muted-foreground">{tr('red_reserved')}</p>}
                        </div>
                    )}
                </PropertySection>
            )}

            <PropertySection title={tr('section_position')}>
                <Pair>
                    <NumberField label="X" value={widget.x} onChange={(v) => onPatch({ x: Math.trunc(v ?? 0) })} />
                    <NumberField label="Y" value={widget.y} onChange={(v) => onPatch({ y: Math.trunc(v ?? 0) })} />
                </Pair>
                <Pair>
                    <NumberField label={tr('width')} onLeave value={widget.w} onChange={(v) => onPatch({ w: Math.max(gridStep, Math.round(v ?? widget.w)) })} />
                    <NumberField label={tr('height')} onLeave value={widget.h} onChange={(v) => onPatch({ h: Math.max(gridStep, Math.round(v ?? widget.h)) })} />
                </Pair>
                <NumberField label={tr('rotation')} value={widget.rotation ?? 0} onChange={(v) => onPatch({ rotation: Math.trunc(v ?? 0) })} />
                <div className="grid gap-2">
                    <Button variant="outline" size="sm" onClick={onForward}><ArrowUp size={16} aria-hidden /> {tr('bring_forward')}</Button>
                    <Button variant="outline" size="sm" onClick={onBackward}><ArrowDown size={16} aria-hidden /> {tr('send_backward')}</Button>
                </div>
            </PropertySection>
        </div>
    );
}

/** The limit a colour starts from, on the row of its colour. */
function BandLimit({ value, label, onChange }: { value: number; label: string; onChange: (v: number) => void }) {
    return <NumberField label={label} value={value} onChange={(v) => { if (v !== undefined) onChange(v); }} />;
}
