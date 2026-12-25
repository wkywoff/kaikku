export function pressOutside(node, close) {
  let outside = true;
  const onDown = (e) => (outside = e.target === node);
  const onUp = (e) => (outside &&= e.target === node);
  const onClick = (e) => {
    if (outside && e.target === node) close();
  };
  node.addEventListener('pointerdown', onDown);
  node.addEventListener('pointerup', onUp);
  node.addEventListener('click', onClick);
  return {
    destroy() {
      node.removeEventListener('pointerdown', onDown);
      node.removeEventListener('pointerup', onUp);
      node.removeEventListener('click', onClick);
    },
  };
}
