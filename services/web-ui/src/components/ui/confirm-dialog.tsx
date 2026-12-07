import {
    Dialog, DialogContent, DialogHeader, DialogTitle,
    DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { useTranslation } from 'react-i18next';

interface Props {
    open: boolean;
    title: string;
    description?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    destructive?: boolean;
    onConfirm: () => void;
    onCancel: () => void;
}

export function ConfirmDialog({
    open, title, description,
    confirmLabel,
    cancelLabel,
    destructive = false,
    onConfirm, onCancel,
}: Props) {
    const { t } = useTranslation();
    return (
        <Dialog open={open} onOpenChange={(v) => { if (!v) onCancel(); }}>
            <DialogContent className="max-w-sm">
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    {description && <DialogDescription>{description}</DialogDescription>}
                </DialogHeader>
                <DialogFooter className="gap-2 mt-2">
                    <Button variant="outline" onClick={onCancel} autoFocus>{cancelLabel ?? t('common.cancel')}</Button>
                    <Button
                        variant={destructive ? 'destructive' : 'default'}
                        onClick={() => { onConfirm(); onCancel(); }}
                    >
                        {confirmLabel ?? (destructive ? t('common.delete') : t('common.confirm'))}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
