import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { driverLabel } from '@/lib/gatewayDrivers';

/**
 * Asks which gateway an action is for, when the list is not filtered by one:
 * a new tag, an import and an export always belong to a gateway.
 */
export function GatewayPickDialog({ title, gateways, onPick, onClose }: {
    title: string;
    gateways: { id: number; name: string; driver_type: string }[];
    onPick: (gatewayId: string) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const [id, setId] = useState(gateways.length === 1 ? String(gateways[0].id) : '');
    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="sm:max-w-md">
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>{t('tagsPage.pick_gateway_desc')}</DialogDescription>
                </DialogHeader>
                <form onSubmit={(e) => { e.preventDefault(); if (id) onPick(id); }} className="contents">
                    <Field label={t('tagsPage.col_gateway')} htmlFor="tag-pick-gateway">
                        <NativeSelect id="tag-pick-gateway" className="w-full" value={id} onChange={(e) => setId(e.target.value)}>
                            <option value="" disabled>{t('tagsPage.pick_gateway')}</option>
                            {gateways.map((g) => <option key={g.id} value={g.id}>{g.name} ({driverLabel(g.driver_type)})</option>)}
                        </NativeSelect>
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!id}>{t('tagsPage.pick_continue')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
