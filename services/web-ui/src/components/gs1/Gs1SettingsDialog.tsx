import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { gs1Api, type Gs1Settings } from '@/api/gs1';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';

/** The organization's GS1 company prefix and the resolver its QR codes point to (administrators). */
export default function Gs1SettingsDialog({ onClose }: { onClose: () => void }) {
    const { data } = useQuery({ queryKey: ['gs1-settings'], queryFn: gs1Api.settings });
    if (!data) return null;
    return <SettingsForm initial={data.settings} defaultResolver={data.default_resolver} onClose={onClose} />;
}

function SettingsForm({ initial, defaultResolver, onClose }: { initial: Gs1Settings; defaultResolver: string; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState({ company_prefix: initial.company_prefix, resolver_url: initial.resolver_url });
    const save = useMutation({
        mutationFn: () => gs1Api.saveSettings(form),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['gs1-settings'] });
            void qc.invalidateQueries({ queryKey: ['gs1-label'] });
            showApiSuccess(t('gs1.settings_saved'));
            onClose();
        },
        onError: (e) => showApiError(e, t('gs1.settings_failed')),
    });
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('gs1.settings')}</DialogTitle>
                    <DialogDescription>{t('gs1.settings_desc')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4">
                    <div className="grid gap-1.5"><Label htmlFor="gs1-prefix">{t('gs1.company_prefix')}</Label>
                        <Input id="gs1-prefix" inputMode="numeric" maxLength={12} value={form.company_prefix}
                            onChange={(e) => setForm({ ...form, company_prefix: e.target.value.replace(/\D/g, '') })} />
                        <p className="text-xs text-muted-foreground">{t('gs1.company_prefix_hint')}</p></div>
                    <div className="grid gap-1.5"><Label htmlFor="gs1-resolver">{t('gs1.resolver')}</Label>
                        <Input id="gs1-resolver" type="url" placeholder={defaultResolver} value={form.resolver_url}
                            onChange={(e) => setForm({ ...form, resolver_url: e.target.value })} />
                        <p className="text-xs text-muted-foreground">{t('gs1.resolver_hint', { url: defaultResolver })}</p></div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
