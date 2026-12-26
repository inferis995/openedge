// The expression language, cut into coloured pieces for the editor and the
// lists (docs/modules/CALCULATED_TAGS.md). Joined back, the pieces are always
// the text they came from: nothing here judges it, the API does.

export type TokenKind = 'tag' | 'function' | 'string' | 'number' | 'operator' | 'text';
export interface Token { kind: TokenKind; text: string }

const PIECE = /\btag\(\s*(?:"(?:[^"\\]|\\.)*"|\d+)\s*\)|"(?:[^"\\]|\\.)*"?|\d+(?:\.\d+)?|[\p{L}_][\p{L}\p{N}_]*|\s+|[^\s"\p{L}\p{N}_]+/gu;
const WORDS = new Set(['and', 'or', 'not', 'let', 'true', 'false']);

export function tokenize(expression: string): Token[] {
    const locals = new Set([...expression.matchAll(/\blet\s+([\p{L}_][\p{L}\p{N}_]*)/gu)].map((m) => m[1]));
    const out: Token[] = [];
    let end = 0;
    for (const m of expression.matchAll(PIECE)) {
        const text = m[0];
        end = m.index + text.length;
        let kind: TokenKind = 'operator';
        if (/^tag\(/.test(text)) kind = 'tag';
        else if (text[0] === '"') kind = 'string';
        else if (/^\d/.test(text)) kind = 'number';
        else if (/^\s/.test(text) || locals.has(text)) kind = 'text';
        else if (WORDS.has(text)) kind = 'operator';
        else if (/^[\p{L}_]/u.test(text)) kind = /^\s*\(/.test(expression.slice(end)) ? 'function' : 'tag';
        out.push({ kind, text });
    }
    if (end < expression.length) out.push({ kind: 'text', text: expression.slice(end) });
    return out;
}

/** The tag a token names by id ("t14", "tag(14)"), or null when it is named otherwise. */
export function tokenTagId(text: string): number | null {
    const m = /^(?:t|tag\(\s*)(\d+)(?:\s*\))?$/i.exec(text);
    return m ? Number(m[1]) : null;
}
