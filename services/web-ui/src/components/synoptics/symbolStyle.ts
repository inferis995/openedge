import type { CSSProperties } from 'react';

/** Width of an outline, and of one that carries the state. */
export const LINE = 2;
export const STATE = 3;

/** Attributes of an outline whose width does not follow the symbol's size. */
export const fixed = { vectorEffect: 'non-scaling-stroke' } as const;

/** The style of what turns while the machine runs (plant-spin, index.css). */
export const spin = (on: boolean, seconds: number, origin = '50px 50px'): CSSProperties =>
    on ? { transformOrigin: origin, animation: `plant-spin ${seconds}s linear infinite` } : {};
