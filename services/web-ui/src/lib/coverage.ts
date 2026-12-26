// For how much of a period its figures are known. A total over a part of it is
// true of that part, and has to say so.
import { formatPercent } from './oee';

/** From this part on a figure stands for the whole period, as in the server's reports (reports.EnoughCoverage). */
const ENOUGH = 0.95;

/** A coverage (0 to 1) a reader has to be told of. */
export function isPartial(coverage: number | null | undefined): coverage is number {
    return coverage !== null && coverage !== undefined && coverage < ENOUGH;
}

/** "62%", never rounded up to a whole. */
export function coverageText(coverage: number, lang: string): string {
    return formatPercent(Math.floor(coverage * 100), 0, lang);
}
