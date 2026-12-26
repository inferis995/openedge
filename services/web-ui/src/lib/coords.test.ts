import { describe, expect, it } from 'vitest';
import { formatCoord, parseCoords } from './coords';

describe('coordinates as people paste them', () => {
    it.each([
        ['39.3592, 16.5142', 39.3592, 16.5142],
        ['-33.8, 151.2', -33.8, 151.2],
        ['40.4168, -3.7038', 40.4168, -3.7038],
        ['-34.6 -58.4', -34.6, -58.4],
        // The sign is of the whole, minutes and seconds too, and of a place less than a degree away.
        [`40°25'0", -3°42'0"`, 40 + 25 / 60, -3.7],
        [`51°30'0", -0°7'30"`, 51.5, -0.125],
        [`40°30'12"N 16°30'0"W`, 40.503333, -16.5],
        [`39° 30' 15" N, 16° 30' 0" E`, 39.504167, 16.5],
        [`39°30'N 16°30'E`, 39.5, 16.5],
        [`40°30'0"N16°30'0"E`, 40.5, 16.5],
        ['S33.8 E151.2', -33.8, 151.2],
        ['N 39.3 E 16.5', 39.3, 16.5],
        ['E 16.5, N 39.3', 39.3, 16.5],
        ['39.3592,16.5142', 39.3592, 16.5142],
        ['39,3592 16,5142', 39.3592, 16.5142],
        ['39,3592; 16,5142', 39.3592, 16.5142],
        ['39,3592, 16,5142', 39.3592, 16.5142],
        ['45 9', 45, 9],
    ])('%s', (text, latitude, longitude) => {
        const p = parseCoords(text);
        expect(p?.latitude).toBeCloseTo(latitude, 6);
        expect(p?.longitude).toBeCloseTo(longitude, 6);
    });

    it('gives back what it wrote, south and west too', () => {
        expect(parseCoords(`${formatCoord(-33.856784)}, ${formatCoord(-151.215297)}`)).toEqual({ latitude: -33.856784, longitude: -151.215297 });
    });

    it.each(['', '39.3592', 'Cosenza', '39.3, 16.5, 12', `39° 70 N`, '-91, 10', '10, -181', '--3, 4'])('refuses "%s"', (text) => expect(parseCoords(text)).toBeNull());
});
