import type { PointState } from '@/api/specialSystems';
import { stateTone } from '@/lib/specialSystems';
import type { StatusTone } from '@/lib/status';

/** On a panel of hundreds of points what is normal is grey: a green lamp per door would hide the one that is red. */
export const panelTone = (s: PointState | undefined): StatusTone => (s === 'normal' ? 'neutral' : stateTone(s));
