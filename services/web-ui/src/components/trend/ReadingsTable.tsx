export interface ReadingsTableProps {
    pens: { id: number; color: string }[];
    period: { from: number; to: number }; // epoch ms
    tz: string;
    onInstant?: (ms: number) => void;
}

/** The readings as they were stored, or values at an interval: a page at a time. */
export function ReadingsTable(_: ReadingsTableProps) {
    return null;
}
