'use strict';
// Store only geometry for the loaded prefix. Positions within each lane are
// monotone, including the case of a very tall cover spanning several screens.
const galleryWindow = (() => {
  function create({mode, columns, width, gap, rowGap, measure}) {
    const count = mode === 'list' ? 1 : columns;
    const step = (width + gap) / count;
    const lanes = Array.from({length: count}, () => []);
    const ends = Array(count).fill(0), boxes = [];
    let rowTop = 0;

    function extend(end) {
      for (let i = boxes.length; i < end; i++) {
        const masonry = mode === 'masonry';
        const col = masonry ? ends.indexOf(Math.min(...ends)) : i % count;
        if (!masonry && col === 0) rowTop = Math.max(...ends);
        const top = masonry ? ends[col] : rowTop;
        const {height, art} = measure(i, step - gap);
        const box = {index: i, left: col * step, top, bottom: top + height, art};
        lanes[col].push(box);
        boxes.push(box);
        ends[col] = box.bottom + rowGap;
      }
    }

    // A scroll never scans all previously loaded works. Return logical order
    // rather than column order so the DOM and the keyboard follow the sort.
    function between(start, end) {
      const hits = [];
      for (const lane of lanes) {
        let lo = 0, hi = lane.length;
        while (lo < hi) {
          const mid = (lo + hi) >>> 1;
          if (lane[mid].bottom <= start) lo = mid + 1;
          else hi = mid;
        }
        for (let i = lo; i < lane.length && lane[i].top < end; i++) hits.push(lane[i].index);
      }
      return hits.sort((a, b) => a - b);
    }
    return {boxes, extend, between, get height() { return boxes.length ? Math.max(...ends) - rowGap : 0; }};
  }
  // Resolve by stable ID, not by the order of the currently mounted cards.
  // Removing a favorite leaves a gap: the successor slides into the old slot.
  function cursor(rows, mark, id) {
    if (!mark) return null;
    const index = rows[mark.index]?.id === id ? mark.index : rows.findIndex(row => row.id === id);
    if (index < 0 && mark.id !== id) return null;
    const slot = index < 0 ? Math.min(mark.index, rows.length) : index;
    return {index, prev: slot - 1, next: index < 0 ? slot : slot + 1};
  }
  // Validate only known fields; old accounts have no display settings.
  const fields = ['title', 'category', 'date', 'tags', 'rating', 'model', 'excerpt'];
  function displayOptions(value) {
    return {
      density: ['dense', 'airy'].includes(value?.density) ? value.density : 'normal',
      pure: value?.pure === true,
      fields: Array.isArray(value?.fields) ? fields.filter(k => value.fields.includes(k)) : fields.slice()
    };
  }
  return {create, cursor, displayOptions};
})();
if (typeof module !== 'undefined') module.exports = galleryWindow;
