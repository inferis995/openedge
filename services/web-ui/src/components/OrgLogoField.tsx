import { useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { isAxiosError } from 'axios';
import { Button } from '@/components/ui/button';
import { organizationsApi } from '@/api/organizations';
import { orgLogoKey, useOrgLogo } from '@/hooks/useOrgLogo';

const MAX_BYTES = 512 * 1024;

/** The organization's logo: a preview, a new one chosen from a file, or none.
 * Saved as soon as a file is chosen. */
export function OrgLogoField({ orgId }: { orgId: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: logo } = useOrgLogo(orgId);
    const input = useRef<HTMLInputElement>(null);
    const [busy, setBusy] = useState(false);

    const run = async (action: () => Promise<void>, ok: string) => {
        setBusy(true);
        try {
            await action();
            await qc.invalidateQueries({ queryKey: orgLogoKey(orgId) });
            toast.success(ok);
        } catch (e) {
            const msg = isAxiosError(e) ? (e.response?.data as { error?: string } | undefined)?.error : undefined;
            toast.error(msg || t('organizationsPage.logo_failed'));
        } finally {
            setBusy(false);
        }
    };

    const onFile = (f: File | undefined) => {
        if (!f) return;
        if (f.size > MAX_BYTES) { toast.error(t('organizationsPage.logo_too_big')); return; }
        void run(() => organizationsApi.setLogo(orgId, f), t('organizationsPage.logo_saved'));
    };

    return (
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:gap-5">
            <div className="flex h-20 w-44 shrink-0 items-center justify-center overflow-hidden rounded-md border bg-background p-2">
                {logo
                    ? <img src={logo} alt="" className="max-h-full max-w-full object-contain" />
                    : <span className="text-sm text-muted-foreground">{t('organizationsPage.logo_none')}</span>}
            </div>
            <div className="flex flex-wrap gap-2">
                <Button type="button" variant="outline" disabled={busy} onClick={() => input.current?.click()}>
                    {logo ? t('organizationsPage.logo_change') : t('organizationsPage.logo_upload')}
                </Button>
                {logo && (
                    <Button type="button" variant="ghost" disabled={busy}
                        onClick={() => void run(() => organizationsApi.deleteLogo(orgId), t('organizationsPage.logo_removed'))}>
                        {t('organizationsPage.logo_remove')}
                    </Button>
                )}
            </div>
            <input ref={input} type="file" accept="image/png,image/jpeg,image/webp" className="hidden"
                onChange={e => { onFile(e.target.files?.[0]); e.target.value = ''; }} />
        </div>
    );
}
