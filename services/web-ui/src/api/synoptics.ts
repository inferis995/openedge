import apiClient from './client';

// A widget is one element on the synoptic canvas. The backend stores the
// `layout` array opaquely (JSONB) — this schema lives entirely in the frontend.
export type SynopticWidgetType =
    | 'value'       // numeric/text readout with unit + threshold coloring
    | 'indicator'   // LED dot: on/off or threshold state
    | 'gauge'       // radial gauge min..max
    | 'tank'        // level tank fill driven by value 0..100
    | 'pump'        // pump symbol, color/spin by running state
    | 'valve'       // valve symbol, open/closed by state
    | 'motor'       // motor symbol, running by state
    | 'fan'         // fan, blades spin while running
    | 'conveyor'    // conveyor belt, rollers move while running
    | 'mixer'       // tank agitator, paddle turns while running
    | 'compressor'  // compressor, pulses while running
    | 'heater'      // electric heater, glows while on
    | 'silo'        // silo/hopper with conical bottom, level 0..100
    | 'pipe'        // static pipe segment (no tag)
    | 'label'       // static text
    | 'bargraph'    // horizontal/vertical linear bar
    | 'button'      // write command button (start/stop/toggle)
    | 'image'       // static image background
    | 'clock'       // real-time clock display
    | 'setpoint'    // numeric setpoint input with write
    | 'html'        // custom HTML page (imported widget) with tag-bound props
    // Building services (HvacSymbols.tsx, SystemSymbols.tsx)
    | 'damper' | 'filter' | 'coil' | 'recovery' | 'humidifier' | 'chiller' | 'boiler' | 'duct' | 'lighting'
    // Single-line diagram, IEC 60617 style (ElectricalSymbols.tsx)
    | 'breaker' | 'disconnector' | 'transformer' | 'busbar' | 'line' | 'meter';

export interface SynopticWidget {
    id: string;
    type: SynopticWidgetType;
    x: number;
    y: number;
    w: number;
    h: number;
    rotation?: number;
    tagId?: number | null;
    label?: string;
    config?: {
        unit?: string;
        decimals?: number;
        min?: number;            // gauge/tank range
        max?: number;
        warnAbove?: number;      // value/indicator thresholds
        critAbove?: number;
        onValue?: number;        // indicator/pump/valve/motor: value considered "on"/"open"/"running"
        color?: string;          // base/static color (pipe, label, symbol tint)
        fontSize?: number;       // label
        vertical?: boolean;      // bargraph: true = vertical fill
        writeValue?: number;     // button: value written on activate (default 1)
        writeOffValue?: number;  // button: value written on deactivate (default 0)
        momentary?: boolean;     // button: true = write on press AND release, false = toggle
        imageUrl?: string;         // image: data URI or URL
        imageObjectFit?: string;   // image: 'fill' | 'contain' | 'cover'
        requireConfirm?: boolean;  // button: ask confirmation before writing
        opacity?: number;          // image: 0-100

        // Binary widgets (indicator, pump, valve, motor, button)
        colorOn?: string;        // color when state=1 (on). default green
        colorOff?: string;       // color when state=0 (off). default grey
        // Single-line symbols: the tag is a double point (2 on, 1 off), or on above energizedAbove.
        doublePoint?: boolean;
        energizedAbove?: number;

        // Lighting and conveyor: the tag's values that mean a warning or a fault.
        // Lighting has 2 and 3 when not given, a conveyor none.
        warnValues?: number[];
        faultValues?: number[];

        // Numeric widgets color bands (value, gauge, bargraph, tank)
        colorBands?: Array<{ above: number; color: string }>;

        // Alarm
        blinkOnAlarm?: boolean;  // blink widget border when tag in alarm

        // Value widget extras
        showTimestamp?: boolean;
        prefix?: string;
        noDataText?: string;
        bgColor?: string;
        tagSecondary?: number;

        // HTML widget extras
        htmlSource?: string;     // full page pasted/imported by the editor
        bindings?: Array<{ prop: string; tagId: number | null }>;
        tsProp?: string;         // prop fed automatically with the newest sample time (unix s)

        // Indicator extras
        indicatorShape?: string;  // 'circle' | 'square' | 'diamond'
        blinkWhenOn?: boolean;
        labelPosition?: string;   // 'below' | 'right' | 'left'

        // Gauge extras
        showTicks?: boolean;
        showMinMax?: boolean;
        arcWidth?: number;
        showUnit?: boolean;

        // Tank extras
        tankOrientation?: string; // 'vertical' | 'horizontal'
        showPercentage?: boolean;
        showValue?: boolean;

        // Pump/Motor extras
        showStatus?: boolean;
        spinSpeed?: string;  // 'slow' | 'normal' | 'fast'

        // Valve extras
        valveType?: string;   // 'butterfly' | 'gate' | 'ball'
        tagPosition?: number; // tag id for analog position 0-100
        showPosition?: boolean;

        // Bargraph extras
        showBarValue?: boolean;
        showScale?: boolean;

        // Button extras
        buttonIcon?: string;  // 'play' | 'stop' | 'power' | 'reset'
        confirmText?: string;
        buttonShape?: string; // 'rounded' | 'rect' | 'circle'
        navigateSynopticId?: number; // navigate to another synoptic page on click (instead of writing)

        // Label extras
        bold?: boolean;
        italic?: boolean;
        textAlign?: string;   // 'left' | 'center' | 'right'
        labelBgColor?: string;
        tagBinding?: number;  // tag id — inserts live value into label text via {{value}}

        // Pipe extras
        flowEnabled?: boolean;
        tagFlow?: number;       // tag id — flow animates when tag >= 1
        flowDirection?: string; // 'right' | 'left' | 'down' | 'up'
        strokeWidth?: number;
        flowColor?: string;

        // Clock extras
        clockFormat?: '24h' | '12h';
        showDate?: boolean;

        // Setpoint extras
        spMin?: number;
        spMax?: number;
        spStep?: number;
        confirmWrite?: boolean;

        [key: string]: unknown;
    };
    locked?: boolean;           // prevents accidental drag in the designer
}

export interface Synoptic {
    id: number;
    org_id: number;
    site_id: number | null;
    area_id: number | null;
    name: string;
    description: string;
    background_color: string;
    canvas_w: number;
    canvas_h: number;
    layout: SynopticWidget[];
    created_at: string;
    updated_at: string;
}

export interface SynopticListResponse {
    items: Synoptic[];
    total: number;
}

interface SynopticPayload {
    name: string;
    description?: string;
    site_id?: number | null;
    area_id?: number | null;
    background_color: string;
    canvas_w: number;
    canvas_h: number;
    layout: SynopticWidget[];

    // The updated_at this editor loaded. The API refuses the save if the row
    // has moved on since, so two engineers with the same drawing open cannot
    // silently overwrite one another — nothing versions synoptics, so the
    // overwritten work is simply gone.
    expected_updated_at?: string;
}

export const synopticsApi = {
    list: (): Promise<SynopticListResponse> =>
        apiClient.get('/synoptics').then(r => r.data),

    get: (id: number): Promise<Synoptic> =>
        apiClient.get(`/synoptics/${id}`).then(r => r.data),

    create: (payload: SynopticPayload): Promise<{ id: number }> =>
        apiClient.post('/synoptics', payload).then(r => r.data),

    /** Answers the row's new updated_at, to echo as expected_updated_at on the next save. */
    update: (id: number, payload: SynopticPayload): Promise<{ status: string; updated_at?: string }> =>
        apiClient.put(`/synoptics/${id}`, payload).then(r => r.data),

    remove: (id: number): Promise<void> =>
        apiClient.delete(`/synoptics/${id}`).then(r => r.data),
};
