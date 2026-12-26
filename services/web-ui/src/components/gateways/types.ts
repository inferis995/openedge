import type { ReactNode } from 'react';

/** What every driver's section takes: its connection_config, and the scan cycle to place among its fields. */
export interface ConfigSectionProps<C> {
    value: C;
    onChange: (c: C) => void;
    /** The gateway form's scan-cycle field; the wizard has none. */
    scan?: ReactNode;
}
