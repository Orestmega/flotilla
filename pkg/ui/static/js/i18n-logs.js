// Texts of the log viewer (logs.js).
export const logsText = {
  en: {
    "logs.title": "Logs: {name}",
    "logs.state.connecting": "connecting…", "logs.state.live": "live", "logs.state.waiting": "not started yet", "logs.state.lost": "reconnecting…",
    "logs.state.ended": "finished", "logs.state.gone": "removed", "logs.state.denied": "no access",

    "logs.search": "Search the logs", "logs.next": "Next match (Enter)", "logs.previous": "Previous match (Shift+Enter)",
    "logs.onlyHits": "Show only lines that match", "logs.clearSearch": "Clear the search (Esc)",
    "logs.hits": "{i} of {n}", "logs.noHits": "no matches",
    "logs.onlyProblems": "Show only errors and warnings", "logs.wrap": "Wrap long lines",
    "logs.copy": "Copy the lines shown", "logs.download": "Download as a file", "logs.clear": "Clear the view", "logs.reload": "Reload",

    "logs.newest": "To the newest line", "logs.new": "{n} {n|new line|new lines}",
    "logs.older": "Older lines are not shown.", "logs.downloadAll": "Download all",

    "logs.liveTitle": "No logs yet", "logs.liveText": "Lines appear here as soon as the program prints something.",
    "logs.endedTitle": "The log is empty", "logs.empty": "The program has not printed anything.",
    "logs.clearedTitle": "The view was cleared", "logs.clearedText": "Reload to see the earlier lines again.",
    "logs.waitingTitle": "The instance has not started yet", "logs.waitingText": "Its logs will appear here by themselves.",
    "logs.lostTitle": "The logs cannot be read right now", "logs.lostText": "The server does not answer. Trying again…",
    "logs.goneTitle": "The instance is gone", "logs.goneText": "Its logs were removed together with it.",
    "logs.deniedTitle": "You may not read these logs", "logs.deniedText": "An administrator of the project can give you access.",
    "logs.filtered": "No line matches the filters", "logs.showAll": "Show all lines",

    "logs.instances": "Instances", "logs.all": "all",
    "logs.chip": "{name} · {node}. Click to hide or show it, double-click to see only this one.",
    "logs.joined": "Instance started", "logs.finished": "Instance finished", "logs.failed": "Instance failed", "logs.stopped": "Instance stopped",
    "logs.unreadable": "Its logs cannot be read right now. {why}",
  },

  uk: {
    "logs.title": "Логи: {name}",
    "logs.state.connecting": "підключення…", "logs.state.live": "наживо", "logs.state.waiting": "ще не запущено", "logs.state.lost": "відновлення зв'язку…",
    "logs.state.ended": "завершено", "logs.state.gone": "видалено", "logs.state.denied": "немає доступу",

    "logs.search": "Пошук у логах", "logs.next": "Наступний збіг (Enter)", "logs.previous": "Попередній збіг (Shift+Enter)",
    "logs.onlyHits": "Лише рядки зі збігами", "logs.clearSearch": "Очистити пошук (Esc)",
    "logs.hits": "{i} з {n}", "logs.noHits": "немає збігів",
    "logs.onlyProblems": "Лише помилки й попередження", "logs.wrap": "Переносити довгі рядки",
    "logs.copy": "Копіювати показані рядки", "logs.download": "Завантажити файлом", "logs.clear": "Очистити вікно", "logs.reload": "Оновити",

    "logs.newest": "До найновішого рядка", "logs.new": "{n} {n|новий рядок|нові рядки|нових рядків}",
    "logs.older": "Старіші рядки не показано.", "logs.downloadAll": "Завантажити всі",

    "logs.liveTitle": "Логів поки немає", "logs.liveText": "Рядки з'являться тут, щойно програма щось виведе.",
    "logs.endedTitle": "Логи порожні", "logs.empty": "Програма нічого не вивела.",
    "logs.clearedTitle": "Вікно очищено", "logs.clearedText": "Оновіть, щоб знову побачити попередні рядки.",
    "logs.waitingTitle": "Екземпляр ще не запущено", "logs.waitingText": "Його логи з'являться тут самі.",
    "logs.lostTitle": "Логи зараз недоступні", "logs.lostText": "Сервер не відповідає. Пробуємо ще раз…",
    "logs.goneTitle": "Екземпляра вже немає", "logs.goneText": "Його логи видалено разом із ним.",
    "logs.deniedTitle": "Ви не можете читати ці логи", "logs.deniedText": "Доступ може надати адміністратор проєкту.",
    "logs.filtered": "Жоден рядок не відповідає фільтрам", "logs.showAll": "Показати всі рядки",

    "logs.instances": "Екземпляри", "logs.all": "усі",
    "logs.chip": "{name} · {node}. Клацніть, щоб сховати чи показати; двічі — щоб бачити лише його.",
    "logs.joined": "Екземпляр запущено", "logs.finished": "Екземпляр завершив роботу", "logs.failed": "Екземпляр завершився з помилкою", "logs.stopped": "Екземпляр зупинено",
    "logs.unreadable": "Його логи зараз недоступні. {why}",
  },
};
