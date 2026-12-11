import { conversationHeaderRows } from '../core/ConversationPlacements';
import type { ConversationHeaderAction } from '../core/ConversationPlacements';
import { savedPromptPlacementRows } from '../core/SavedPromptPlacements';
import type { UIPlacementChoice, UIPlacementFormFactor, UIPlacementRow } from '../core/UIPlacementProjection';
import type { UIPlacementEditorStatus } from '../core/UIPlacementReads';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { savedPromptsFor, SavedPromptsStore } from '../models/SavedPromptsStore';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ConversationLayoutSettings {
  @Require @Param model: ClientModel;
  @Require @Param formFactor: UIPlacementFormFactor;
  @Require @Param active: boolean;
  @Local private environment: NativeEnvironment = nativeEnvironment;
  private get promptStore(): SavedPromptsStore { return savedPromptsFor(this.model); }

  @Computed get headerRows(): UIPlacementRow[] {
    return conversationHeaderRows(this.model.publicPlacementRead, this.formFactor, this.model.publicPlacementEditorStatus);
  }

  @Computed get headerStatus(): UIPlacementEditorStatus {
    const status = this.model.publicPlacementEditorStatus;
    return status === 'ready' && this.headerRows.every((row: UIPlacementRow) => !row.canEdit) ? 'legacy' : status;
  }

  @Computed get promptRows(): UIPlacementRow[] {
    return savedPromptPlacementRows(this.model.activePrivatePlacements(), this.formFactor,
      this.model.privatePlacementEditorStatus, this.promptStore.promptsFor(this.model));
  }

  aboutToAppear(): void { this.loadPrompts(); }

  @Monitor('active', 'model', 'model.profile', 'model.connected')
  loadPrompts(): void {
    if (this.active) this.promptStore.configure(this.model);
  }

  private noticeKey(status: UIPlacementEditorStatus): string {
    switch (status) {
      case 'loading': return 'conversation_layout_checking';
      case 'saving': return 'saving';
      case 'legacy': return 'conversation_layout_legacy';
      case 'offline':
      case 'unavailable': return 'conversation_layout_offline';
      case 'conflict': return 'conversation_layout_conflict';
      case 'failed': return 'conversation_layout_unconfirmed';
      case 'ready': return '';
    }
  }

  private choices(row: UIPlacementRow): UIPlacementChoice[] {
    return row.canRestore ? ['pinned', 'more', 'hidden', 'restore'] : ['pinned', 'more', 'hidden'];
  }

  private positionLabel(choice: UIPlacementChoice, prompt: boolean): string {
    switch (choice) {
      case 'pinned': return tr(prompt ? 'conversation_layout_above_draft' : 'conversation_layout_in_title');
      case 'more': return tr(prompt ? 'conversation_layout_in_quick_commands' : 'conversation_layout_in_more');
      case 'hidden': return tr('conversation_layout_hidden');
      case 'restore': return tr('conversation_layout_restore');
    }
  }

  private editorKey(): string {
    return JSON.stringify([this.model.scope(), this.model.connectionGeneration(), this.formFactor]);
  }

  private edit(row: UIPlacementRow, index: number, key: string, prompt: boolean): void {
    const choice = this.choices(row)[index];
    if (!this.active || key !== this.editorKey() || !choice || choice === row.visibility) return;
    const current = (prompt ? this.promptRows : this.headerRows).find((entry: UIPlacementRow) => entry.id === row.id);
    if (current?.canEdit && current.visibility === row.visibility && (choice !== 'restore' || current.canRestore)) {
      if (prompt) void this.model.editSavedPromptPlacement(this.formFactor, row.id, choice);
      else void this.model.editConversationHeader(this.formFactor, row.id as ConversationHeaderAction, choice);
    }
  }

  @Builder detail(key: string) {
    Text(tr(key))
      .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.secondary)
      .width('100%')
  }

  @Builder positionRow(row: UIPlacementRow, label: string, key: string, prompt: boolean) {
    Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.SpaceBetween, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
      Text(label)
        .fontSize(Tokens.typeSize('cardTitle', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontColor(Colors.ink)
        .constraintSize({ maxWidth: '100%' })
        .padding({ right: Tokens.inset, top: Tokens.fine, bottom: Tokens.fine })
      Select(this.choices(row).map((choice: UIPlacementChoice): SelectOption => ({ value: this.positionLabel(choice, prompt) })))
        .attributeModifier(SelectStyles.inline)
        .selected(this.choices(row).indexOf(row.visibility))
        .value(this.positionLabel(row.visibility, prompt))
        .enabled(this.active && row.canEdit)
        .accessibilityText(label + ' · ' + this.positionLabel(row.visibility, prompt))
        .onSelect((index: number) => this.edit(row, index, key, prompt))
        .id('settings.conversation-layout.' + row.id)
    }.width('100%').padding(Tokens.inset)
  }

  @Builder placementRows(prompt: boolean) {
    Column() {
      ForEach(prompt ? this.promptRows : this.headerRows, (row: UIPlacementRow, index: number) => {
        if (index > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        this.positionRow(row, prompt ? row.label : tr(row.label), this.editorKey(), prompt)
      }, (row: UIPlacementRow) => this.editorKey() + ':' + row.id + ':' + row.label + ':' + row.visibility +
        ':' + String(row.canEdit) + ':' + String(row.canRestore))
    }.backgroundColor(Colors.surface).borderRadius(Tokens.card).width('100%')
  }

  @Builder promptSection() {
    Text(tr('conversation_layout_prompt_shortcuts'))
      .fontSize(Tokens.typeSize('cardTitle', this.environment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('cardTitle'))
      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
      .fontColor(Colors.ink)
      .accessibilityGroup(true)
    this.detail('conversation_layout_prompt_scope')
    if (this.promptRows.length > 0) {
      this.placementRows(true)
    } else if (this.promptStore.state === 'ready') {
      this.detail('conversation_layout_no_prompts')
    }
    if (this.noticeKey(this.model.privatePlacementEditorStatus)) {
      this.detail(this.noticeKey(this.model.privatePlacementEditorStatus))
    }
    if (this.promptStore.state === 'failed') {
      Text(this.promptStore.error)
        .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
    }
    if (this.model.privatePlacementEditorStatus === 'unavailable' || this.promptStore.state === 'failed') {
      Button(tr('retry')).attributeModifier(ButtonStyles.quiet).enabled(this.active)
        .onClick(() => {
          if (!this.active) return;
          if (this.model.privatePlacementEditorStatus === 'unavailable') void this.model.retryPrivatePlacements();
          if (this.promptStore.state === 'failed') void this.promptStore.refresh(this.model);
        }).id('settings.conversation-layout.prompts.retry')
    }
  }

  build() {
    Scroll() {
      Column({ space: Tokens.inset }) {
        this.detail(this.formFactor === 'compact' ? 'conversation_layout_scope_compact' : 'conversation_layout_scope_regular')
        this.placementRows(false)
        this.detail('conversation_layout_title_overflow')
        if (this.noticeKey(this.headerStatus)) this.detail(this.noticeKey(this.headerStatus))
        if (this.headerStatus === 'unavailable') {
          Button(tr('retry'))
            .attributeModifier(ButtonStyles.quiet)
            .enabled(this.active)
            .onClick(() => { if (this.active) void this.model.retryPublicPlacements(); })
            .id('settings.conversation-layout.retry')
        }
        this.promptSection()
      }.width('100%').padding(Tokens.page).alignItems(HorizontalAlign.Start)
    }.width('100%').height('100%').align(Alignment.TopStart)
      .backgroundColor(Colors.sheetBackground)
      .id('settings.conversation-layout')
  }
}
