(() => {
  "use strict";

  function render(suggestions, onSelect, disabled = false) {
    if (!suggestions || typeof suggestions !== "object") return null;
    const container = document.createElement("div");
    container.className = "ask-followups";
    container.setAttribute("role", "group");
    container.setAttribute("aria-label", "建議問題");
    for (const [key, title] of [["similar", "類似問題"], ["related", "相關／延伸問題"]]) {
      const questions = Array.isArray(suggestions[key])
        ? suggestions[key].filter((question) => typeof question === "string" && question.trim()).slice(0, 3)
        : [];
      if (!questions.length) continue;
      const label = document.createElement("div");
      label.className = "suggestion-label";
      label.textContent = title;
      const chips = document.createElement("div");
      chips.className = "suggestion-chips";
      chips.setAttribute("role", "group");
      chips.setAttribute("aria-label", title);
      questions.forEach((question) => {
        const button = document.createElement("button");
        button.type = "button";
        button.dataset.question = question.trim();
        button.textContent = question.trim();
        button.disabled = Boolean(disabled);
        button.addEventListener("click", () => {
          if (!button.disabled) return onSelect(button.dataset.question);
        });
        chips.append(button);
      });
      container.append(label, chips);
    }
    return container.children.length ? container : null;
  }

  window.VidoraAskSuggestions = { render };
})();
