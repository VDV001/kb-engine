(() => {
  "use strict";

  const status = document.querySelector("#status");
  const here = document.querySelector("#open-here");
  const paired = document.querySelector("#open-paired");
  function render() {
    const reference = location.hash.slice(1);
    if (reference.length !== 32 || !/^[0-9a-f]{32}$/u.test(reference)) {
      here.hidden = paired.hidden = true;
      here.removeAttribute("href");
      paired.removeAttribute("href");
      status.textContent = "Ссылка на сводку недействительна.";
      return;
    }
    here.href = "dvk-ozon://attention/v1/" + reference;
    paired.href = "/m/#ozon-summary=" + reference;
    here.hidden = paired.hidden = false;
    status.textContent = "С компьютера можно открыть DVK сразу. С телефона передайте ссылку в привязанное окно.";
  }
  window.addEventListener("hashchange", render);
  render();
})();
