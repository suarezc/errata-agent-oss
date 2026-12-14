package runner

// EventRecipeHinted is the event type recorded when a site recipe once
// hinted a browser tool result. Recipes are deprecated;
// nothing writes this event, but old rows use it.
const EventRecipeHinted = "recipe.hinted"
