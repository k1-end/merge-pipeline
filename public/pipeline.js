'use strict';

document.addEventListener('submit', (event) => {
    if (event.target.dataset.confirm && !window.confirm(event.target.dataset.confirm)) event.preventDefault();
});
