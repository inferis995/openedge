import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Copy } from '@/components/icons';
import { IconButton } from '@/components/ui/icon-button';
import { cn } from '@/lib/utils';

export function CopyTopic({ topic, className }: { topic: string; className?: string }) {
    const { t } = useTranslation();
    const copy = () => {
        void navigator.clipboard?.writeText(topic).then(
            () => toast.success(t('uns.copied')),
            () => toast.error(t('uns.copy_failed')),
        );
    };
    return <IconButton icon={Copy} size="sm" label={t('uns.copy_topic')} className={className} onClick={(e) => { e.stopPropagation(); copy(); }} />;
}

/** A topic in full: it breaks after its slashes, so a level stays in one piece. */
export function TopicText({ topic, className }: { topic: string; className?: string }) {
    return (
        <code className={cn('[overflow-wrap:anywhere]', className)}>
            {topic.split('/').map((level, i) => <Fragment key={i}>{i > 0 && <>/<wbr /></>}{level}</Fragment>)}
        </code>
    );
}
