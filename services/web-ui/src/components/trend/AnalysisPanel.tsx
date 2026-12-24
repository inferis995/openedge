export type AnalysisView = 'stats' | 'distribution' | 'states' | 'limits' | 'compare';

export interface AnalysisPanelProps {
    /** The pens, in the order and with the colours of the chart. */
    pens: { id: number; color: string }[];
    period: { from: number; to: number }; // epoch ms
    tz: string;
    view: AnalysisView;
    onViewChange: (v: AnalysisView) => void;
    /** Of the two tags compared, kept in the page's address. */
    xy?: [number, number];
    onXyChange?: (xy: [number, number]) => void;
    /** Shows an instant on the chart: when the maximum was. */
    onInstant?: (ms: number) => void;
}

/** What the server says about the pens over the period on screen. */
export function AnalysisPanel(_: AnalysisPanelProps) {
    return null;
}
