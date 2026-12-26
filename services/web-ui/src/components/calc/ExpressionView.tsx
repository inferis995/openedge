import { cn } from '@/lib/utils';
import { tokenize, tokenTagId, type TokenKind } from './tokens';

const COLOUR: Record<TokenKind, string> = {
    tag: 'text-chart-1', function: 'text-chart-4', string: 'text-chart-6', number: '', operator: 'text-muted-foreground', text: '',
};

/** The text of an expression in colour, character for character: what lies under the editor. */
export function HighlightedExpression({ text }: { text: string }) {
    return <>{tokenize(text).map((tk, i) => <span key={i} className={COLOUR[tk.kind]}>{tk.text}</span>)}</>;
}

/**
 * An expression to read: the tags it names by id ("t14") are written with
 * their name, so a rule can be understood without looking its tags up.
 */
export function ExpressionView({ expression, inputs = [], className }: {
    expression: string;
    inputs?: { id: number; alias: string }[];
    className?: string;
}) {
    return (
        <code className={cn('text-xs leading-5 break-words', className)} title={expression}>
            {tokenize(expression).map((tk, i) => {
                const id = tk.kind === 'tag' ? tokenTagId(tk.text) : null;
                const alias = id === null ? undefined : inputs.find((x) => x.id === id)?.alias;
                return alias
                    ? <span key={i} className={cn('font-sans font-medium', COLOUR.tag)}>{alias}</span>
                    : <span key={i} className={COLOUR[tk.kind]}>{tk.text}</span>;
            })}
        </code>
    );
}
