export function whenSeen(node, act) {
  const observer = new IntersectionObserver((entries) => entries[entries.length - 1].isIntersecting && act());
  observer.observe(node);
  return {
    destroy: () => observer.disconnect(),
  };
}
