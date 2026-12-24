import { useAuthStore } from '@/stores/useAuthStore';

/** Whether the user may take the history out of the system: a button that would answer 403 is not shown. */
export const useCanExport = (): boolean =>
    useAuthStore((s) => s.user?.role === 'admin' || s.user?.permissions?.can_export_data === true);
