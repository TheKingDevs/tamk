# HMR — exemplos

O bridge do `tamk dev` faz duas coisas: troca CSS sem reload e
recarrega a página nas demais mudanças. Não há API JavaScript
para registrar handlers — os exemplos abaixo são padrões de
página que funcionam bem com esse comportamento.

## Estrutura típica

```
src/main/assets/
├── index.html
├── css/styles.css
├── js/app.js
└── images/
```

## CSS com troca a quente

Stylesheets ligados por `<link rel="stylesheet">` são trocados
sem reload ao salvar o `.css` — estado da página (scroll,
formulário, variáveis JS) é preservado:

```html
<link rel="stylesheet" href="css/styles.css">
```

CSS embutido em `<style>` no `index.html` não é trocado a
quente: a mudança recarrega a página.

## Estado que sobrevive ao reload

Mudanças em `.js`/HTML recarregam a página. Para não perder o
que estava na tela durante o desenvolvimento, guarde o estado
em `sessionStorage` e restaure na carga:

```javascript
const saved = sessionStorage.getItem('dev-state');
if (saved) restore(JSON.parse(saved));
addEventListener('beforeunload', () => {
  sessionStorage.setItem('dev-state', JSON.stringify(snapshot()));
});
```

Isso é código da sua página, não do tamk — remova ou proteja
antes de publicar se não quiser o comportamento no app final.
