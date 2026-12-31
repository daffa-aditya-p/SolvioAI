import { useEffect, type RefObject } from 'react';

/** Reveal below-the-fold content once; never hide content already in view. */
export function useReveal(root: RefObject<HTMLElement | null>, revision: string) {
  useEffect(() => {
    const container = root.current;
    if (!container || !('IntersectionObserver' in window)) return;

    const motion = window.matchMedia('(prefers-reduced-motion: reduce)');
    const items = Array.from(container.querySelectorAll<HTMLElement>('[data-reveal]'));
    let observer: IntersectionObserver | undefined;

    function revealInViewport() {
      const viewportBottom = window.innerHeight + 80;
      for (const item of items) {
        if (item.dataset.revealState !== 'pending') continue;
        const rect = item.getBoundingClientRect();
        if (rect.top < viewportBottom) {
          observer?.unobserve(item);
          item.dataset.revealState = 'visible';
        }
      }
    }

    function observe() {
      observer?.disconnect();
      if (motion.matches) {
        items.forEach((item) => { item.dataset.revealState = 'visible'; });
        return;
      }

      const viewportBottom = window.innerHeight + 80;
      observer = new IntersectionObserver((entries, currentObserver) => {
        for (const entry of entries) {
          if (!entry.isIntersecting && entry.boundingClientRect.bottom > 0) continue;
          (entry.target as HTMLElement).dataset.revealState = entry.isIntersecting ? 'entered' : 'visible';
          currentObserver.unobserve(entry.target);
        }
      }, { threshold: 0.01, rootMargin: '0px 0px 80px 0px' });

      for (const item of items) {
        if (item.dataset.revealState === 'entered' || item.dataset.revealState === 'visible') continue;
        if (item.getBoundingClientRect().top < viewportBottom) {
          item.dataset.revealState = 'visible';
        } else {
          item.dataset.revealState = 'pending';
          observer.observe(item);
        }
      }
    }

    // Reveal items inside the jump target immediately when navigating via hash links.
    function revealHashTarget() {
      const id = window.location.hash.slice(1);
      if (id) {
        const target = document.getElementById(id);
        if (target) {
          const targets = [
            ...(target.hasAttribute('data-reveal') ? [target] : []),
            ...Array.from(target.querySelectorAll<HTMLElement>('[data-reveal]')),
          ];
          for (const item of targets) {
            observer?.unobserve(item);
            item.dataset.revealState = 'visible';
          }
        }
      }
      requestAnimationFrame(revealInViewport);
      window.setTimeout(revealInViewport, 250);
    }

    // Once keyboard focus reaches an item, it stays visible even if it bypassed the observer band.
    function showFocused(event: FocusEvent) {
      const item = (event.target as Element | null)?.closest<HTMLElement>('[data-reveal]');
      if (!item || item.dataset.revealState !== 'pending') return;
      observer?.unobserve(item);
      item.dataset.revealState = 'visible';
    }

    observe();
    motion.addEventListener('change', observe);
    window.addEventListener('hashchange', revealHashTarget);
    container.addEventListener('focusin', showFocused);
    return () => {
      observer?.disconnect();
      motion.removeEventListener('change', observe);
      window.removeEventListener('hashchange', revealHashTarget);
      container.removeEventListener('focusin', showFocused);
    };
  }, [root, revision]);
}
