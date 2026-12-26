import { useState } from 'react';
import { Input } from '@/components/ui/input';

/** Words divided by spaces, none of them empty. */
export function WordsInput({ id, words, onWordsChange }: { id: string; words?: string[]; onWordsChange: (w: string[] | undefined) => void }) {
    const [text, setText] = useState((words ?? []).join(' '));
    return (
        <Input id={id} value={text} className="font-mono" autoComplete="off" spellCheck={false} onChange={(e) => {
            setText(e.target.value);
            const next = e.target.value.split(/[\s,]+/).filter(Boolean);
            onWordsChange(next.length ? next : undefined);
        }} />
    );
}
