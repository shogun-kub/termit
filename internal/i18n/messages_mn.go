package i18n

// The server's menu. The node's catalog lives in messages.go; these are merged with it, so a key is
// available to both binaries and a test walks the union.

const (
	MnTitle     Key = "mn.title"
	MnNoToken   Key = "mn.no_token"
	MnTokenHint Key = "mn.token_hint"
	MnTokenFrom Key = "mn.token_from"
	MnBadChoice Key = "mn.bad_choice"

	MnEntryStatusLabel      Key = "mn.entry.status.label"
	MnEntryStatusHint       Key = "mn.entry.status.hint"
	MnEntryNodesLabel       Key = "mn.entry.nodes.label"
	MnEntryNodesHint        Key = "mn.entry.nodes.hint"
	MnEntryInvitesLabel     Key = "mn.entry.invites.label"
	MnEntryInvitesHint      Key = "mn.entry.invites.hint"
	MnEntryCheckLabel       Key = "mn.entry.check.label"
	MnEntryCheckHint        Key = "mn.entry.check.hint"
	MnEntryPolicyLabel      Key = "mn.entry.policy.label"
	MnEntryPolicyHint       Key = "mn.entry.policy.hint"
	MnEntrySubLabel         Key = "mn.entry.sub.label"
	MnEntrySubHint          Key = "mn.entry.sub.hint"
	MnEntryAdminLabel       Key = "mn.entry.admin.label"
	MnEntryAdminHint        Key = "mn.entry.admin.hint"
	MnEntryBackupLabel      Key = "mn.entry.backup.label"
	MnEntryBackupHint       Key = "mn.entry.backup.hint"
	MnEntryUpdateLabel      Key = "mn.entry.update.label"
	MnEntryUpdateHint       Key = "mn.entry.update.hint"
	MnEntryEpochLabel       Key = "mn.entry.epoch.label"
	MnEntryEpochHint        Key = "mn.entry.epoch.hint"
	MnEntryUpdateCheckLabel Key = "mn.entry.updatecheck.label"
	MnEntryUpdateCheckHint  Key = "mn.entry.updatecheck.hint"
	MnPromptUpdate          Key = "mn.prompt.update"
	MnEntryHelpLabel        Key = "mn.entry.help.label"
	MnEntryHelpHint         Key = "mn.entry.help.hint"
	MnEntryFirewallLabel    Key = "mn.entry.firewall.label"
	MnEntryFirewallHint     Key = "mn.entry.firewall.hint"
	MnEntryBansLabel        Key = "mn.entry.bans.label"
	MnEntryBansHint         Key = "mn.entry.bans.hint"
	MnEntryGuardLabel       Key = "mn.entry.guard.label"
	MnEntryGuardHint        Key = "mn.entry.guard.hint"
	MnEntryRestoreLabel     Key = "mn.entry.restore.label"
	MnEntryRestoreHint      Key = "mn.entry.restore.hint"
	MnEntryUninstallLabel   Key = "mn.entry.uninstall.label"
	MnEntryUninstallHint    Key = "mn.entry.uninstall.hint"
	MnPromptUninstall       Key = "mn.prompt.uninstall"
	MnPromptPurge           Key = "mn.prompt.purge"
	MnNodesHead             Key = "mn.nodes.head"
	MnNodesListLabel        Key = "mn.nodes.list.label"
	MnNodesListHint         Key = "mn.nodes.list.hint"
	MnNodesShowLabel        Key = "mn.nodes.show.label"
	MnNodesShowHint         Key = "mn.nodes.show.hint"
	MnNodesApproveLabel     Key = "mn.nodes.approve.label"
	MnNodesApproveHint      Key = "mn.nodes.approve.hint"
	MnNodesRejectLabel      Key = "mn.nodes.reject.label"
	MnNodesRejectHint       Key = "mn.nodes.reject.hint"
	MnNodesBlockLabel       Key = "mn.nodes.block.label"
	MnNodesBlockHint        Key = "mn.nodes.block.hint"
	MnNodesUnblockLabel     Key = "mn.nodes.unblock.label"
	MnNodesUnblockHint      Key = "mn.nodes.unblock.hint"
	MnNodesRemoveLabel      Key = "mn.nodes.remove.label"
	MnNodesRemoveHint       Key = "mn.nodes.remove.hint"
	MnNodesReissueLabel     Key = "mn.nodes.reissue.label"
	MnNodesReissueHint      Key = "mn.nodes.reissue.hint"
	MnNodesAgentKeyLabel    Key = "mn.nodes.agentkey.label"
	MnNodesAgentKeyHint     Key = "mn.nodes.agentkey.hint"
	MnNodesForgetLabel      Key = "mn.nodes.forget.label"
	MnNodesForgetHint       Key = "mn.nodes.forget.hint"
	MnNodesHandoffLabel     Key = "mn.nodes.handoff.label"
	MnNodesHandoffHint      Key = "mn.nodes.handoff.hint"
	MnNodesAdoptLabel       Key = "mn.nodes.adopt.label"
	MnNodesAdoptHint        Key = "mn.nodes.adopt.hint"
	MnInvitesHead           Key = "mn.invites.head"
	MnInvitesListLabel      Key = "mn.invites.list.label"
	MnInvitesListHint       Key = "mn.invites.list.hint"
	MnInvitesCreateLabel    Key = "mn.invites.create.label"
	MnInvitesCreateHint     Key = "mn.invites.create.hint"
	MnInvitesPolicyLabel    Key = "mn.invites.policy.label"
	MnInvitesPolicyHint     Key = "mn.invites.policy.hint"
	MnPolicyByInviteLabel   Key = "mn.policy.mode.invite.label"
	MnPolicyByInviteHint    Key = "mn.policy.mode.invite.hint"
	MnPolicyByApprovalLabel Key = "mn.policy.mode.approval.label"
	MnPolicyByApprovalHint  Key = "mn.policy.mode.approval.hint"
	MnPolicyOpenLabel       Key = "mn.policy.mode.open.label"
	MnPolicyOpenHint        Key = "mn.policy.mode.open.hint"
	MnPromptOpenMode        Key = "mn.prompt.open_mode"
	MnInvitesRevokeLabel    Key = "mn.invites.revoke.label"
	MnInvitesRevokeHint     Key = "mn.invites.revoke.hint"
	MnPolicyHead            Key = "mn.policy.head"
	MnPolicyShowLabel       Key = "mn.policy.show.label"
	MnPolicyShowHint        Key = "mn.policy.show.hint"
	MnPolicySetLabel        Key = "mn.policy.set.label"
	MnPolicySetHint         Key = "mn.policy.set.hint"
	MnSubHead               Key = "mn.sub.head"
	MnSubRotateLabel        Key = "mn.sub.rotate.label"
	MnSubRotateHint         Key = "mn.sub.rotate.hint"
	MnGroupStateLabel       Key = "mn.group.state.label"
	MnGroupStateHint        Key = "mn.group.state.hint"
	MnGroupDefenceLabel     Key = "mn.group.defence.label"
	MnGroupDefenceHint      Key = "mn.group.defence.hint"
	MnGroupServiceLabel     Key = "mn.group.service.label"
	MnGroupServiceHint      Key = "mn.group.service.hint"
	MnPromptNode            Key = "mn.prompt.node"
	MnPickNodePrompt        Key = "mn.pick_node.prompt"
	MnPickNodeCancel        Key = "mn.pick_node.cancel"
	MnPickNodeNone          Key = "mn.pick_node.none"
	MnPickNodeOffline       Key = "mn.pick_node.offline"
	MnPickNodeMiss          Key = "mn.pick_node.miss"
	MnPickNodeMany          Key = "mn.pick_node.many"
	MnPromptReason          Key = "mn.prompt.reason"
	MnPromptHandoffPeer     Key = "mn.prompt.handoffpeer"
	MnPromptHandoff         Key = "mn.prompt.handoff"
	MnPromptAdoptPeer       Key = "mn.prompt.adoptpeer"
	MnPromptAdopt           Key = "mn.prompt.adopt"
	MnPromptEpoch           Key = "mn.prompt.epoch"
	MnPromptNote            Key = "mn.prompt.note"
	MnPromptInviteCode      Key = "mn.prompt.invite_code"
	MnPromptCheckAll        Key = "mn.prompt.check_all"
	MnPromptSetting         Key = "mn.prompt.setting"
	MnPromptValue           Key = "mn.prompt.value"
	MnPromptRotateAdmin     Key = "mn.prompt.rotate_admin"
	MnPromptTokenFile       Key = "mn.prompt.token_file"
	MnPromptPublicName      Key = "mn.prompt.public_name"
)

var messagesMNRU = map[Key]string{
	MnTitle:     "Termit\u00a0— сервер",
	MnNoToken:   "Админского токена нет: административные действия не сработают",
	MnTokenHint: "передайте --token-file <путь> в меню или задайте %s / %s",
	MnTokenFrom: "админский токен из %s",
	MnBadChoice: "%q не из списка",

	MnEntryStatusLabel:      "Состояние",
	MnEntryStatusHint:       "сервер, узлы и расписание проверок",
	MnEntryNodesLabel:       "Узлы",
	MnEntryNodesHint:        "список, подробности, одобрение, блокировка, удаление, перевыпуск",
	MnEntryInvitesLabel:     "Приглашения",
	MnEntryInvitesHint:      "создать, показать, отозвать коды",
	MnEntryCheckLabel:       "Проверить сейчас",
	MnEntryCheckHint:        "один узел или вся прокси-сеть",
	MnEntryPolicyLabel:      "Политика",
	MnEntryPolicyHint:       "показать и изменить пороги планировщика",
	MnEntrySubLabel:         "Подписка",
	MnEntrySubHint:          "показать или сменить токен подписки узла",
	MnEntryAdminLabel:       "Админский токен",
	MnEntryAdminHint:        "сменить учётные данные всех админских команд",
	MnEntryBackupLabel:      "Резервная копия",
	MnEntryBackupHint:       "записать согласованный снимок",
	MnEntryUpdateLabel:      "Обновить сервер",
	MnEntryUpdateHint:       "поставить свежий релиз и перезапустить сервер; предыдущий бинарник остаётся рядом",
	MnEntryUpdateCheckLabel: "Проверить обновление",
	MnEntryUpdateCheckHint:  "спросить GitHub, есть ли новее; ничего не устанавливает",
	MnPromptUpdate:          "Заменить бинарник сервера и перезапустить его?",
	MnEntryHelpLabel:        "Справка",
	MnEntryHelpHint:         "все команды и флаги",
	MnEntryFirewallLabel:    "Межсетевой экран",
	MnEntryFirewallHint:     "таблица хоста: состояние, включить, выключить, подтвердить",
	MnEntryBansLabel:        "Баны",
	MnEntryBansHint:         "какие адреса забанены стражем и какие вами",
	MnEntryGuardLabel:       "Движок банов",
	MnEntryGuardHint:        "работает ли страж и сколько адресов он забанил",
	MnEntryRestoreLabel:     "Восстановить из копии",
	MnEntryRestoreHint:      "вернуть базу и сертификаты из архива; сервер сначала нужно остановить",
	MnEntryUninstallLabel:   "Удалить сервер",
	MnEntryUninstallHint:    "снять его юниты и vhost nginx; --purge удаляет ещё конфигурацию, базу, сертификаты, webroot и пользователя",
	MnPromptUninstall:       "Удалить сервер? Его юниты и vhost nginx будут сняты, узел на этой машине продолжит работать.",
	MnPromptPurge:           "Удалить также конфигурацию, базу, сертификаты, webroot и пользователя? Это необратимо.",

	MnNodesHead:          "узлы",
	MnNodesListLabel:     "Список",
	MnNodesListHint:      "домен, состояние, последняя проверка",
	MnNodesShowLabel:     "Показать",
	MnNodesShowHint:      "всё про один узел",
	MnNodesApproveLabel:  "Одобрить",
	MnNodesApproveHint:   "принять ожидающий узел",
	MnNodesRejectLabel:   "Отклонить",
	MnNodesRejectHint:    "отказать ожидающему узлу",
	MnNodesBlockLabel:    "Заблокировать",
	MnNodesBlockHint:     "перестать отдавать его в подписках",
	MnNodesUnblockLabel:  "Разблокировать",
	MnNodesUnblockHint:   "вернуть его в прокси-сеть",
	MnNodesRemoveLabel:   "Удалить",
	MnNodesRemoveHint:    "убрать из реестра",
	MnNodesReissueLabel:  "Выпустить заново",
	MnNodesReissueHint:   "новая идентичность узла; старый ключ сразу перестаёт работать",
	MnNodesAgentKeyLabel: "Ключ агента",
	MnNodesAgentKeyHint:  "показать текущий ключ, не ломая узел",
	MnNodesForgetLabel:   "Забыть запись",
	MnNodesForgetHint:    "удалить запись домена, чтобы узел мог вступить заново",
	MnNodesHandoffLabel:  "Передать узел другому серверу",
	MnNodesHandoffHint:   "узел переедет к другому серверу; новый агентский ключ будет показан",
	MnNodesAdoptLabel:    "Принять узлы погибшего сервера",
	MnNodesAdoptHint:     "если ведущий сервер не вернётся: узлы продолжат работать без визита",
	MnEntryEpochLabel:    "Сменить эпоху парных учётных данных",
	MnEntryEpochHint:     "перевыпускает все пары сразу; узлы подхватят при следующей синхронизации",
	MnPromptHandoffPeer:  "Имя пира из mesh.peers:",
	MnPromptHandoff:      "Передать узел? Он не сможет синхронизироваться, пока вы не установите новый ключ.",
	MnPromptAdoptPeer:    "Имя погибшего пира из mesh.peers:",
	MnPromptAdopt:        "Принять его узлы? Если он ещё отвечает, это раскол, и нужна передача.",
	MnPromptEpoch:        "Перевыпустить все парные учётные данные? Пока оба узла пары не синхронизируются, трафик между ними встанет.",

	MnInvitesHead:           "приглашения",
	MnInvitesListLabel:      "Список",
	MnInvitesListHint:       "коды, остаток использований и срок",
	MnInvitesCreateLabel:    "Создать",
	MnInvitesCreateHint:     "напечатать код один раз для нового узла",
	MnInvitesPolicyLabel:    "Правила вступления",
	MnInvitesPolicyHint:     "кого сервер пускает и с чьего разрешения",
	MnPolicyByInviteLabel:   "По приглашению",
	MnPolicyByInviteHint:    "код от оператора, и узел сразу активен после проверок",
	MnPolicyByApprovalLabel: "По приглашению и одобрению",
	MnPolicyByApprovalHint:  "код от оператора, но узел ждёт одобрения",
	MnPolicyOpenLabel:       "Открыто, без приглашения",
	MnPolicyOpenHint:        "каждый, кто знает адрес, может вступить",
	MnPromptOpenMode:        "Открыть вступление без приглашений? Любой, кто узнает адрес, станет узлом", MnInvitesRevokeLabel: "Отозвать",
	MnInvitesRevokeHint: "сделать код непригодным",

	MnPolicyHead:      "политика",
	MnPolicyShowLabel: "Показать",
	MnPolicyShowHint:  "пороги в силе и откуда они",
	MnPolicySetLabel:  "Изменить",
	MnPolicySetHint:   "поменять один порог",

	MnSubHead:        "подписка",
	MnSubRotateLabel: "Сменить токен",
	MnSubRotateHint:  "напечатать новый токен; старый URL перестанет работать",

	MnGroupStateLabel:   "Состояние",
	MnGroupStateHint:    "сервер, проверка, пороги, страж",
	MnGroupDefenceLabel: "Защита",
	MnGroupDefenceHint:  "межсетевой экран и баны",
	MnGroupServiceLabel: "Обслуживание",
	MnGroupServiceHint:  "токен, резервные копии, восстановление, удаление",
	MnPromptNode:        "Узел: домен, ID или часть домена (пусто\u00a0— отмена)",
	MnPickNodePrompt:    "какой узел?",
	MnPickNodeCancel:    "отмена",
	MnPickNodeNone:      "в прокси-сети пока нет узлов",
	MnPickNodeOffline:   "сервер не ответил, списка нет: введите домен или ID вручную",
	MnPickNodeMiss:      "нет такого узла: %s",
	MnPickNodeMany:      "под это подходит несколько узлов (%d)\u00a0— выберите номер из списка",
	MnPromptReason:      "Причина (попадёт в историю состояния)",
	MnPromptNote:        "Заметка, чтобы помнить, для кого он",
	MnPromptInviteCode:  "Код приглашения для отзыва (пусто\u00a0— отмена)",
	MnPromptCheckAll:    "Проверить все узлы вместо одного?",
	MnPromptSetting:     "Настройка, например check_interval",
	MnPromptValue:       "Значение, пусто\u00a0— снять переопределение",
	MnPromptRotateAdmin: "Сменить админский токен? Все скрипты и таймеры с ним перестанут работать",
	MnPromptTokenFile:   "Записать новый токен в файл (пусто\u00a0— напечатать один раз)",
	MnPromptPublicName:  "Публичное имя сервера для URL (пусто\u00a0— не включать)",
}

var messagesMNEN = map[Key]string{
	MnTitle:     "Termit — server",
	MnNoToken:   "no admin token: admin actions will refuse to run",
	MnTokenHint: "pass --token-file <path> to the menu, or export %s / %s",
	MnTokenFrom: "admin token from %s",
	MnBadChoice: "%q is not one of the choices",

	MnEntryStatusLabel:      "Status",
	MnEntryStatusHint:       "server, nodes and the check schedule",
	MnEntryNodesLabel:       "Nodes",
	MnEntryNodesHint:        "list, inspect, approve, block, remove, reissue, forget",
	MnEntryInvitesLabel:     "Invites",
	MnEntryInvitesHint:      "create, list, revoke codes",
	MnEntryCheckLabel:       "Check now",
	MnEntryCheckHint:        "one node, or the whole mesh",
	MnEntryPolicyLabel:      "Policy",
	MnEntryPolicyHint:       "show and change scheduler thresholds",
	MnEntrySubLabel:         "Subscription",
	MnEntrySubHint:          "show or rotate a node's subscription token",
	MnEntryAdminLabel:       "Admin token",
	MnEntryAdminHint:        "rotate the credential every admin command uses",
	MnEntryBackupLabel:      "Backup",
	MnEntryBackupHint:       "write a consistent snapshot",
	MnEntryUpdateLabel:      "Update the server",
	MnEntryUpdateHint:       "install the newest release and restart; the previous binary stays beside it",
	MnEntryUpdateCheckLabel: "Check for an update",
	MnEntryUpdateCheckHint:  "ask GitHub whether a newer release exists; installs nothing",
	MnPromptUpdate:          "Replace the server's binary and restart it?",
	MnEntryHelpLabel:        "Help",
	MnEntryHelpHint:         "every command and flag",
	MnEntryFirewallLabel:    "Firewall",
	MnEntryFirewallHint:     "the host table: status, on, off, confirm",
	MnEntryBansLabel:        "Bans",
	MnEntryBansHint:         "what the guard banned, and what you blocked yourself",
	MnEntryGuardLabel:       "Guard",
	MnEntryGuardHint:        "whether the ban engine runs, and how much it banned",
	MnEntryRestoreLabel:     "Restore from a snapshot",
	MnEntryRestoreHint:      "put the database and certificates back from an archive; stop the server first",
	MnEntryUninstallLabel:   "Uninstall the server",
	MnEntryUninstallHint:    "remove its units and nginx vhost; --purge also removes configuration, database, certificates, webroot and user",
	MnPromptUninstall:       "Uninstall the server? Its units and nginx vhost are removed; a node on this host keeps serving.",
	MnPromptPurge:           "Also remove the configuration, database, certificates, webroot and service user? This cannot be undone.",

	MnNodesHead:          "nodes",
	MnNodesListLabel:     "List",
	MnNodesListHint:      "domain, state, last check",
	MnNodesShowLabel:     "Show",
	MnNodesShowHint:      "everything about one node",
	MnNodesApproveLabel:  "Approve",
	MnNodesApproveHint:   "accept a pending node",
	MnNodesRejectLabel:   "Reject",
	MnNodesRejectHint:    "refuse a pending node",
	MnNodesBlockLabel:    "Block",
	MnNodesBlockHint:     "stop serving it in subscriptions",
	MnNodesUnblockLabel:  "Unblock",
	MnNodesUnblockHint:   "let it back in",
	MnNodesRemoveLabel:   "Remove",
	MnNodesRemoveHint:    "drop it from the registry",
	MnNodesReissueLabel:  "Reissue",
	MnNodesReissueHint:   "a new identity for the node; the old key stops at once",
	MnNodesAgentKeyLabel: "Agent key",
	MnNodesAgentKeyHint:  "print the current key without breaking the node",
	MnNodesForgetLabel:   "Forget",
	MnNodesForgetHint:    "drop the record so the domain can be enrolled again",
	MnNodesHandoffLabel:  "Hand a node to another server",
	MnNodesHandoffHint:   "hands the node over inside the mesh; prints its new agent key",
	MnNodesAdoptLabel:    "Take over a gone server's nodes",
	MnNodesAdoptHint:     "when the home is gone for good: the nodes keep working without a visit",
	MnEntryEpochLabel:    "Rotate the pair credentials",
	MnEntryEpochHint:     "re-keys every pair at once; nodes pick it up at their next sync",
	MnPromptHandoffPeer:  "Peer name from mesh.peers:",
	MnPromptHandoff:      "Hand the node over? It cannot sync until you install the new key.",
	MnPromptAdoptPeer:    "Gone peer's name in mesh.peers:",
	MnPromptAdopt:        "Take its nodes over? If it still answers, that is a split brain — use a handoff.",
	MnPromptEpoch:        "Rotate every pair credential? Traffic between two nodes stops until both have synced.",

	MnInvitesHead:           "invites",
	MnInvitesListLabel:      "List",
	MnInvitesListHint:       "codes, uses left and expiry",
	MnInvitesCreateLabel:    "Create",
	MnInvitesCreateHint:     "print a code once for one new node",
	MnInvitesPolicyLabel:    "Enrollment rules",
	MnInvitesPolicyHint:     "who the server lets in, and on whose word",
	MnPolicyByInviteLabel:   "By invite",
	MnPolicyByInviteHint:    "a code from the operator, and the node is active once its checks pass",
	MnPolicyByApprovalLabel: "By invite and approval",
	MnPolicyByApprovalHint:  "a code from the operator, and the node waits for an approval",
	MnPolicyOpenLabel:       "Open, no invite",
	MnPolicyOpenHint:        "anyone who knows the address can register",
	MnPromptOpenMode:        "Open enrollment to anyone? Whoever learns the address becomes a node", MnInvitesRevokeLabel: "Revoke",
	MnInvitesRevokeHint: "make a code unusable",

	MnPolicyHead:      "policy",
	MnPolicyShowLabel: "Show",
	MnPolicyShowHint:  "thresholds in force and where they come from",
	MnPolicySetLabel:  "Set",
	MnPolicySetHint:   "change one threshold",

	MnSubHead:        "subscription",
	MnSubRotateLabel: "Rotate",
	MnSubRotateHint:  "print a new token; the old URL stops working",

	MnGroupStateLabel:   "State",
	MnGroupStateHint:    "server, check, thresholds, the guard",
	MnGroupDefenceLabel: "Defence",
	MnGroupDefenceHint:  "firewall and bans",
	MnGroupServiceLabel: "Service",
	MnGroupServiceHint:  "token, backups, restore, uninstall",
	MnPromptNode:        "Node: domain, id or part of a domain (empty cancels)",
	MnPickNodePrompt:    "which node?",
	MnPickNodeCancel:    "cancel",
	MnPickNodeNone:      "the mesh has no nodes yet",
	MnPickNodeOffline:   "the server did not answer, so there is no list: type the domain or id",
	MnPickNodeMiss:      "no such node: %s",
	MnPickNodeMany:      "that matches %d nodes — pick one by its number",
	MnPromptReason:      "Reason, recorded with the state change",
	MnPromptNote:        "Note, so you remember who it is for",
	MnPromptInviteCode:  "Invite code to revoke (empty cancels)",
	MnPromptCheckAll:    "Check every node instead of one?",
	MnPromptSetting:     "Setting, for example check_interval",
	MnPromptValue:       "Value, empty to clear the override",
	MnPromptRotateAdmin: "Rotate the admin token? Every script and timer using it stops working now",
	MnPromptTokenFile:   "Write the new token to this file (empty to print it once)",
	MnPromptPublicName:  "Server's public name, for the URL (empty to leave it out)",
}
