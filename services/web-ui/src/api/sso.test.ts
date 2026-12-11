import { describe, expect, it } from 'vitest';
import { ssoLoginUrl } from './sso';
import en from '@/i18n/locales/en/sso.json';
import it_ from '@/i18n/locales/it/sso.json';

type Tree = { [k: string]: string | Tree };
const keys = (t: Tree, p = ''): string[] =>
    Object.entries(t).flatMap(([k, v]) => (typeof v === 'string' ? [p + k] : keys(v, `${p}${k}.`)));

describe('single sign-on', () => {
    it('starts by e-mail or by organization code', () => {
        expect(ssoLoginUrl(' mario@acme.it ')).toBe('/api/auth/sso/oidc/login?email=mario%40acme.it');
        expect(ssoLoginUrl('acme')).toBe('/api/auth/sso/oidc/login?org=acme');
    });

    it('has the same strings in Italian and English', () => {
        expect(keys(it_ as Tree).sort()).toEqual(keys(en as Tree).sort());
    });
});
