// Keep previously shared private-video links working after the workspace move.
(() => {
  const hash = window.location.hash;
  if (/^#video=[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/.test(hash)) {
    window.location.replace(`/workspace${hash}`);
  }
})();
