/** Normalize numeric values by removing the smallest value.
 * @param {number[]} values The input measurements.
 * @returns {number[]} A normalized copy of the measurements.
 */
export function normalize(values) {
  if (!Array.isArray(values)) throw new TypeError("values must be an array");
  const minimum = Math.min(...values);
  return values.map((value) => value - minimum);
}
