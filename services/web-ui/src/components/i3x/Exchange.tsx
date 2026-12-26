import { useTranslation } from 'react-i18next';

/** The call behind what is shown above it, and its answer as it came. */
export function Exchange({ path, answer, note }: { path: string; answer: unknown; note?: string }) {
    const { t } = useTranslation();
    return (
        <details className="border-t text-sm">
            <summary className="cursor-pointer px-4 py-3 font-medium">{t('i3xPage.exchange')}</summary>
            <div className="space-y-2 px-4 pb-4">
                <p className="break-all font-mono text-xs">GET {path}</p>
                {note && <p className="text-xs text-muted-foreground">{note}</p>}
                <pre tabIndex={0} className="max-h-96 overflow-auto rounded-md border bg-muted p-3 font-mono text-xs">{JSON.stringify(answer, null, 2)}</pre>
            </div>
        </details>
    );
}
