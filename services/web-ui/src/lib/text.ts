/** The first letter in capitals, the rest as it is: a word of a sentence that stands on its own as a label. */
export const upperFirst = (s: string) => s.charAt(0).toLocaleUpperCase() + s.slice(1);
