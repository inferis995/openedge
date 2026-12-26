import { useEffect, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

/**
 * One setting: label, what it does, the control. Label and help on the left
 * from md upwards, the control on the right; stacked on a phone.
 */
export function SettingsField({ id, label, help, children, className }: {
    /** The control's id: the label points at it. */
    id?: string;
    label: ReactNode;
    help?: ReactNode;
    children: ReactNode;
    className?: string;
}) {
    return (
        <div className={cn('grid gap-2 py-4 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] md:gap-6', className)}>
            <div className="space-y-1">
                <Label htmlFor={id} className="text-sm font-medium">{label}</Label>
                {help && <p id={id ? `${id}-help` : undefined} className="text-xs text-muted-foreground">{help}</p>}
            </div>
            <div className="min-w-0">{children}</div>
        </div>
    );
}

/**
 * The save bar of a form that saves together: it appears when something
 * changed, says so, and offers to save or put back. Leaving the page with
 * unsaved changes asks first (the browser's own question on reload/close).
 */
export function SaveBar({ dirty, saving, valid = true, onSave, onReset, className }: {
    dirty: boolean;
    saving?: boolean;
    valid?: boolean;
    onSave: () => void;
    onReset: () => void;
    className?: string;
}) {
    const { t } = useTranslation();
    useEffect(() => {
        if (!dirty) return;
        const warn = (e: BeforeUnloadEvent) => { e.preventDefault(); };
        window.addEventListener('beforeunload', warn);
        return () => window.removeEventListener('beforeunload', warn);
    }, [dirty]);
    return (
        <div role="region" aria-label={t('shell.form.save_bar')}
            className={cn('flex flex-col-reverse gap-2 sm:flex-row sm:items-center sm:justify-end', className)}>
            <p className="text-xs text-muted-foreground sm:mr-auto" aria-live="polite">
                {dirty ? t('shell.form.unsaved') : t('shell.form.all_saved')}
            </p>
            {dirty && <Button variant="outline" onClick={onReset} disabled={saving}>{t('shell.form.discard')}</Button>}
            <Button onClick={onSave} disabled={!dirty || !valid || saving}>
                {saving ? t('shell.form.saving') : t('shell.form.save')}
            </Button>
        </div>
    );
}
