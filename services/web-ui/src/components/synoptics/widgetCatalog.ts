import type { SynopticWidget } from '@/api/synoptics';

/** The shelves of the editor's palette, in the order they are shown. */
export const WIDGET_GROUPS = ['values', 'machines', 'hvac', 'electrical', 'page'] as const;
export type WidgetGroup = (typeof WIDGET_GROUPS)[number];

export interface WidgetCatalogEntry {
    type: SynopticWidget['type'];
    group: WidgetGroup;
    label: string;
    needsTag: boolean;
    defaultW: number;
    defaultH: number;
}

// label is an i18n key: render it with t(label).
// Lives here (not in SynopticWidget.tsx) so that file only exports
// components — mixing values and components breaks fast refresh lint.
export const WIDGET_CATALOG: WidgetCatalogEntry[] = [
    { type: 'value', group: 'values', label: 'synopticWidget.type_value', needsTag: true, defaultW: 110, defaultH: 56 },
    { type: 'gauge', group: 'values', label: 'synopticWidget.type_gauge', needsTag: true, defaultW: 90, defaultH: 90 },
    { type: 'tank', group: 'machines', label: 'synopticWidget.type_tank', needsTag: true, defaultW: 70, defaultH: 110 },
    { type: 'bargraph', group: 'values', label: 'synopticWidget.type_bargraph', needsTag: true, defaultW: 120, defaultH: 30 },
    { type: 'indicator', group: 'values', label: 'synopticWidget.type_indicator', needsTag: true, defaultW: 50, defaultH: 56 },
    { type: 'pump', group: 'machines', label: 'synopticWidget.type_pump', needsTag: true, defaultW: 70, defaultH: 70 },
    { type: 'valve', group: 'machines', label: 'synopticWidget.type_valve', needsTag: true, defaultW: 70, defaultH: 70 },
    { type: 'motor', group: 'machines', label: 'synopticWidget.type_motor', needsTag: true, defaultW: 80, defaultH: 70 },
    { type: 'fan', group: 'machines', label: 'synopticWidget.type_fan', needsTag: true, defaultW: 70, defaultH: 80 },
    { type: 'conveyor', group: 'machines', label: 'synopticWidget.type_conveyor', needsTag: true, defaultW: 160, defaultH: 60 },
    { type: 'mixer', group: 'machines', label: 'synopticWidget.type_mixer', needsTag: true, defaultW: 80, defaultH: 100 },
    { type: 'compressor', group: 'machines', label: 'synopticWidget.type_compressor', needsTag: true, defaultW: 70, defaultH: 80 },
    { type: 'heater', group: 'machines', label: 'synopticWidget.type_heater', needsTag: true, defaultW: 80, defaultH: 70 },
    { type: 'silo', group: 'machines', label: 'synopticWidget.type_silo', needsTag: true, defaultW: 80, defaultH: 120 },
    // Building services: air handling units, plant rooms, lighting.
    { type: 'damper', group: 'hvac', label: 'synopticWidget.type_damper', needsTag: true, defaultW: 70, defaultH: 70 },
    { type: 'filter', group: 'hvac', label: 'synopticWidget.type_filter', needsTag: true, defaultW: 50, defaultH: 80 },
    { type: 'coil', group: 'hvac', label: 'synopticWidget.type_coil', needsTag: true, defaultW: 60, defaultH: 80 },
    { type: 'recovery', group: 'hvac', label: 'synopticWidget.type_recovery', needsTag: true, defaultW: 80, defaultH: 80 },
    { type: 'humidifier', group: 'hvac', label: 'synopticWidget.type_humidifier', needsTag: true, defaultW: 60, defaultH: 80 },
    { type: 'chiller', group: 'hvac', label: 'synopticWidget.type_chiller', needsTag: true, defaultW: 100, defaultH: 80 },
    { type: 'boiler', group: 'hvac', label: 'synopticWidget.type_boiler', needsTag: true, defaultW: 70, defaultH: 90 },
    { type: 'duct', group: 'hvac', label: 'synopticWidget.type_duct', needsTag: false, defaultW: 160, defaultH: 40 },
    { type: 'lighting', group: 'hvac', label: 'synopticWidget.type_lighting', needsTag: true, defaultW: 80, defaultH: 80 },
    // Single-line diagram (IEC 60617): coloured by the state of their tag.
    { type: 'breaker', group: 'electrical', label: 'synopticWidget.type_breaker', needsTag: true, defaultW: 40, defaultH: 70 },
    { type: 'disconnector', group: 'electrical', label: 'synopticWidget.type_disconnector', needsTag: true, defaultW: 40, defaultH: 70 },
    { type: 'transformer', group: 'electrical', label: 'synopticWidget.type_transformer', needsTag: true, defaultW: 50, defaultH: 80 },
    { type: 'busbar', group: 'electrical', label: 'synopticWidget.type_busbar', needsTag: true, defaultW: 240, defaultH: 16 },
    { type: 'line', group: 'electrical', label: 'synopticWidget.type_line', needsTag: true, defaultW: 160, defaultH: 16 },
    { type: 'meter', group: 'electrical', label: 'synopticWidget.type_meter', needsTag: true, defaultW: 64, defaultH: 64 },
    { type: 'button', group: 'values', label: 'synopticWidget.type_button', needsTag: true, defaultW: 90, defaultH: 44 },
    { type: 'html', group: 'page', label: 'synopticWidget.type_html', needsTag: false, defaultW: 480, defaultH: 300 },
    { type: 'setpoint', group: 'values', label: 'synopticWidget.type_setpoint', needsTag: true, defaultW: 110, defaultH: 70 },
    { type: 'pipe', group: 'machines', label: 'synopticWidget.type_pipe', needsTag: false, defaultW: 120, defaultH: 14 },
    { type: 'label', group: 'page', label: 'synopticWidget.type_label', needsTag: false, defaultW: 100, defaultH: 30 },
    { type: 'image', group: 'page', label: 'synopticWidget.type_image', needsTag: false, defaultW: 200, defaultH: 150 },
    { type: 'clock', group: 'page', label: 'synopticWidget.type_clock', needsTag: false, defaultW: 130, defaultH: 56 },
];

/** Symbols of earlier releases, still in saved pages, and what draws them now. */
const FORMER_TYPES: Record<string, SynopticWidget['type'] | undefined> = { agl: 'lighting', bhs: 'conveyor' };

export function currentWidget(w: SynopticWidget): SynopticWidget {
    const type = FORMER_TYPES[w.type];
    if (!type) return w;
    // The old belt had usual fault and warning values, today's has none.
    const usual = type === 'conveyor' ? { faultValues: [3], warnValues: [2] } : {};
    return { ...w, type, config: { ...usual, ...w.config } };
}
