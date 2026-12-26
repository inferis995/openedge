import { useTranslation } from 'react-i18next';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';

const MOUSE = ['zoom', 'wheel', 'pan', 'double', 'measure'] as const;
const KEYS = ['arrows', 'fast', 'readings', 'ends', 'zoom', 'pages', 'back', 'ab', 'note'] as const;

/** What the mouse and the keys do on the chart. */
export function ChartHelp({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    return (
        <Dialog open onOpenChange={o => { if (!o) onClose(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('trendPage.help')}</DialogTitle>
                    <DialogDescription>{t('trendPage.help_keys_when')}</DialogDescription>
                </DialogHeader>
                <Gestures title={t('trendPage.help_mouse')} rows={MOUSE.map(k => [t(`trendPage.mouse_${k}`), t(`trendPage.mouse_${k}_does`)])} />
                <Gestures title={t('trendPage.help_keys')} rows={KEYS.map(k => [t(`trendPage.key_${k}`), t(`trendPage.key_${k}_does`)])} />
            </DialogContent>
        </Dialog>
    );
}

function Gestures({ title, rows }: { title: string; rows: [string, string][] }) {
    return (
        <section>
            <h3 className="pb-1 text-sm font-semibold">{title}</h3>
            <dl className="divide-y text-sm">
                {rows.map(([how, what]) => (
                    <div key={how} className="grid grid-cols-[10rem_minmax(0,1fr)] gap-3 py-1.5">
                        <dt className="text-muted-foreground">{how}</dt>
                        <dd>{what}</dd>
                    </div>
                ))}
            </dl>
        </section>
    );
}
