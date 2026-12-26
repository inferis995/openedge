import { useTranslation } from 'react-i18next';
import { Hand } from '@/components/icons';
import { Alert } from '@/components/ui/alert';
import type { Tag } from '@/types';
import { forcedNow } from '../tagFields';
import { forcedText } from './tagValue';

/** The value a tag is held at by hand, by whom, until when and why. Nothing when it is not. */
export function ForcedNote({ tag }: { tag: Tag }) {
    const { t } = useTranslation();
    if (forcedNow(tag) === null) return null;
    return (
        <Alert variant="warning">
            <Hand aria-hidden />
            <div>
                <p className="font-semibold">{forcedText(t, tag)}</p>
                {tag.forced_reason && <p className="wrap-anywhere">{tag.forced_reason}</p>}
            </div>
        </Alert>
    );
}
