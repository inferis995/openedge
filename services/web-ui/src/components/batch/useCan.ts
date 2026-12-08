import { useAuthStore } from '@/stores/useAuthStore';

/** Whether the user may do what a permission grants: an administrator
 * always, another user with the permission (can_manage_recipes is the
 * engineer's and QA's, can_write_tags the operator's). */
export function useCan(permission: string): boolean {
    const user = useAuthStore((s) => s.user);
    if (!user) return false;
    return user.role === 'admin' || !!user.permissions?.[permission];
}
