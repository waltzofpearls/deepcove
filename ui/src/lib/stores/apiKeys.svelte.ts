// Counts the API key changes made on this page, so a card that shows whether a node holds a key can
// ask again at once and not wait for its next poll.
export const apiKeyChanges = $state({ count: 0 });
