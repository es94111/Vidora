<script setup lang="ts">
/* eslint-disable vue/no-mutating-props -- `state` is the share-scoped model
   service (its refs are owned state, like a store), not declarative data. */
/**
 * ShareAccessBlock — the share.html:94-119 access column: status, error,
 * unlock form (S04), selection hint and retry entry (S03/S05).
 *
 * Copy and structure are the legacy guest markup verbatim, including the
 * assistive labels. AGENTS.md/§1.4.8: nothing viewer-facing here discloses
 * record retention — the privacy note stays exactly the legacy text.
 */
import type { ShareViewerState } from "./shareViewState";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

const props = defineProps<{ state: ShareViewerState }>();

function onSubmit(): void {
  void props.state.submitUnlock();
}
</script>

<template>
  <div class="share-access" data-testid="share-access">
    <p
      class="processing-notice share-status"
      role="status"
      aria-live="polite"
      data-testid="share-status"
    >{{ state.statusText.value }}</p>
    <p class="share-error" role="alert" :hidden="!state.errorText.value" data-testid="share-error">{{ state.errorText.value }}</p>
    <form
      class="share-unlock"
      :hidden="!state.unlockVisible.value"
      aria-labelledby="shareUnlockTitle"
      aria-describedby="sharePrivacy"
      data-testid="share-unlock"
      @submit.prevent="onSubmit"
    >
      <div class="share-unlock-head">
        <span class="share-unlock-badge"><svg class="icon" aria-hidden="true"><use href="#i-shield"/></svg></span>
        <h2 id="shareUnlockTitle">{{ SHARE_VIEWER_COPY.unlockTitle }}</h2>
      </div>
      <fieldset :disabled="state.unlockBusy.value">
        <legend class="sr-only">{{ SHARE_VIEWER_COPY.unlockLegend }}</legend>
        <div id="sharePasswordRow" :hidden="!state.passwordRequired.value">
          <label for="shareGuestPassword">{{ SHARE_VIEWER_COPY.passwordLabel }}</label>
          <input
            id="shareGuestPassword"
            v-model="state.passwordValue.value"
            type="password"
            maxlength="128"
            autocomplete="off"
            :required="state.passwordRequired.value"
          >
        </div>
        <div id="shareGoogleRow" :hidden="!state.googleRequired.value">
          <p id="shareGoogleHelp">{{ SHARE_VIEWER_COPY.googleHelp }}</p>
          <p
            id="shareGoogleStatus"
            role="status"
            aria-live="polite"
            :data-state="state.googleStatusState.value"
          >{{ state.googleStatusText.value }}</p>
          <button
            id="shareGoogleLogin"
            class="outline-button"
            type="button"
            aria-describedby="shareGoogleHelp"
            :disabled="state.unlockBusy.value"
            data-testid="share-google-login"
            @click="state.startGoogle()"
          >{{ state.googleButtonLabel.value }}</button>
        </div>
        <p id="sharePrivacy">{{ SHARE_VIEWER_COPY.privacyNote }}</p>
        <button
          id="shareUnlockButton"
          class="primary-button"
          type="submit"
          :disabled="state.unlockDisabled.value"
          data-testid="share-unlock-submit"
        >{{ state.unlockButtonLabel.value }}</button>
      </fieldset>
    </form>
    <p
      class="share-selection-hint"
      :hidden="!state.selectionHintVisible.value"
      data-testid="share-selection-hint"
    >{{ state.selectionHintText.value }}</p>
    <button
      id="shareRetry"
      type="button"
      :hidden="!state.retryVisible.value"
      data-testid="share-retry"
      @click="state.initialize()"
    >{{ SHARE_VIEWER_COPY.retry }}</button>
    <noscript><p class="share-error">{{ SHARE_VIEWER_COPY.noscript }}</p></noscript>
  </div>
</template>
