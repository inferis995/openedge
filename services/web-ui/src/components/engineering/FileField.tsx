import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { X } from '@/components/icons';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { cn } from '@/lib/utils';

/** A file to give: its name once chosen, in the user's language (the browser's own control speaks its own). */
export function FileField({ label, hint, optional, accept, file, onFile, className }: {
    label: string; hint?: ReactNode; optional?: boolean; accept: string; file: File | null; onFile: (f: File | null) => void; className?: string;
}) {
    const { t } = useTranslation();
    const id = useId();
    return (
        <Field label={label} htmlFor={id} hint={hint} optional={optional} className={className}>
            <div className="flex h-9 items-stretch overflow-hidden rounded-md border border-input bg-card text-sm focus-within:border-ring focus-within:ring-1 focus-within:ring-ring max-sm:h-11">
                <label className="flex min-w-0 flex-1 cursor-pointer items-stretch">
                    <span className="flex shrink-0 items-center border-r border-input/60 bg-muted/60 px-3 font-medium hover:bg-accent">{t(file ? 'engineering.file.change' : 'engineering.file.choose')}</span>
                    <span className={cn('flex min-w-0 items-center px-3', !file && 'text-muted-foreground')}>
                        <span className="truncate">{file?.name ?? t('engineering.file.none')}</span>
                    </span>
                    <input id={id} type="file" accept={accept} className="sr-only" onChange={(e) => {
                        const f = e.target.files?.[0];
                        e.target.value = '';
                        if (f) onFile(f);
                    }} />
                </label>
                {file && <IconButton icon={X} size="sm" label={t('engineering.file.remove')} className="h-full" onClick={() => onFile(null)} />}
            </div>
        </Field>
    );
}
