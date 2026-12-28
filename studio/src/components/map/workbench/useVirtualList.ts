import { useMemo, useState } from 'react';

export interface VirtualListRange {
  startIndex: number;
  endIndex: number;
  offsetTop: number;
  totalHeight: number;
  onScroll: (scrollTop: number) => void;
}

export function useVirtualList(
  itemCount: number,
  rowHeight: number,
  viewportHeight: number,
  overscan = 4,
): VirtualListRange {
  const [scrollTop, setScrollTop] = useState(0);

  return useMemo(() => {
    const safeViewport = Math.max(rowHeight, viewportHeight);
    const visibleCount = Math.ceil(safeViewport / rowHeight);
    const startIndex = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
    const maxRender = Math.min(40, visibleCount + overscan * 2);
    const endIndex = Math.min(itemCount, startIndex + maxRender);
    return {
      startIndex,
      endIndex,
      offsetTop: startIndex * rowHeight,
      totalHeight: itemCount * rowHeight,
      onScroll: setScrollTop,
    };
  }, [itemCount, rowHeight, viewportHeight, overscan, scrollTop]);
}
