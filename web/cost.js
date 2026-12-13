'use strict'
const estimate = document.getElementById('estimate')
const audioRate = document.getElementById('audioRate')
const textRate = document.getElementById('textRate')
function updateCost() {
  const audio = audioRate.valueAsNumber * estimate.dataset.audio / 60
  const text = textRate.valueAsNumber * estimate.dataset.chars / 1e6
  estimate.value = audioRate.validity.valid && textRate.validity.valid
    ? 'Geschätzt ' + (audio + text).toLocaleString('de-DE',{style:'currency',currency:'USD'})
    : 'Eigene Preise eingeben'
}
audioRate.oninput = textRate.oninput = updateCost
