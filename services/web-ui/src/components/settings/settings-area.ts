import { createContext, useContext } from 'react';

/**
 * Whether a page is drawn inside the settings area (/settings/…). The
 * settings layout provides it (SettingsAreaProvider); pages that also live
 * elsewhere read it to leave out what the area already draws.
 */
export const InSettingsContext = createContext(false);

export function useInSettings(): boolean {
    return useContext(InSettingsContext);
}
