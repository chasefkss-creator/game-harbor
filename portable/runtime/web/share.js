'use strict';
// Joining from an invite link, and Host inviting friends to a running world.
(() => {
  const wait = ms => new Promise(resolve => setTimeout(resolve, ms));

  async function until(find) {
    for (let i = 0; i < 150; i++) {
      const found = find();
      if (found) return found;
      await wait(100);
    }
  }

  async function joinFromLink() {
    const link = /^#join=(valheim|zomboid|palworld)\.([0-9A-F]{12})$/.exec(location.hash);
    if (!link) return;
    history.replaceState(null, '', location.pathname + location.search);
    const [, game, code] = link;
    const card = await until(() => document.querySelector('.games [data-id="' + game + '"]'));
    if (!card) return;
    if (!$('requests').hidden) $('new').click();  // A live request opens the page on the request list.
    card.click();
    $('create').classList.add('settings');  // On a phone the world list is behind Continue.
    const viking = game === 'valheim';
    const form = await until(() => {
      const node = $(viking ? 'vhJoin' : 'dsJoin');
      return !node.closest('[hidden]') && !$(viking ? 'vhJoinButton' : 'dsJoinButton').disabled && node;
    });
    if (!form) return note('Could not open the invite. Enter this code under Have a Game Harbor invite: ' + code);
    $(viking ? 'vhInvite' : 'dsInvite').value = code;
    form.requestSubmit();
    const problem = $(viking ? 'vhProblem' : 'dsProblem'), result = $(viking ? 'vhResult' : 'dsResult');
    await until(() => !problem.hidden || result.textContent.startsWith('World added'));
    // Say it beside the invite too, with what to do next.
    if (!problem.hidden) return note(problem.textContent + ' Ask the host whether the world is still running.');
    note(result.textContent);
  }

  function note(text) {
    const line = document.createElement('p');
    line.id = 'joinNote';
    line.setAttribute('role', 'status');
    line.style.cssText = 'padding:12px 16px;border-radius:12px;background:#2a3051';
    line.textContent = text;
    document.querySelector('main').prepend(line);
    line.scrollIntoView({block:'start'});
  }

  // Must run straight from the tap: browsers only let a page copy then.
  function copyNow(text, parent) {
    const box = document.createElement('textarea');
    box.value = text;
    box.readOnly = true;
    box.style.cssText = 'position:fixed;left:-9999px';
    parent.append(box);
    box.select();
    let done = false;
    try { done = document.execCommand('copy'); } catch {}
    box.remove();
    return done ? Promise.resolve() :
      navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject(Error('No clipboard'));
  }

  function inviteDialog() {
    let dialog = $('shareDialog');
    if (!dialog) {
      dialog = document.createElement('dialog');
      dialog.id = 'shareDialog';
      document.body.append(dialog);
    }
    return dialog;
  }

  function quickCopy(button, text) {
    const label = button.textContent;
    copyNow(text, document.body).then(() => {
      button.textContent = 'Copied';
      setTimeout(() => { if (button.textContent === 'Copied') button.textContent = label; }, 2000);
    }, () => {
      // Show the message selected, so it can still be copied by hand.
      const dialog = inviteDialog();
      dialog.innerHTML = '<h2>Copy this invite</h2><pre style="white-space:pre-wrap;user-select:all"></pre>' +
        '<div class="dialogActions"><button type="button">Close</button></div>';
      dialog.querySelector('pre').textContent = text;
      dialog.querySelector('button').onclick = () => dialog.close();
      dialog.onclose = () => dialog.replaceChildren();
      dialog.showModal();
      window.getSelection().selectAllChildren(dialog.querySelector('pre'));
    });
  }

  const dialog = $('friendDialog');
  let session = 0, expiry;
  function clearDialog() {
    ++session;
    clearTimeout(expiry);
    for (const id of ['friendCopy','friendPassword','friendRevoke']) {
      $(id).hidden = true;
      $(id).disabled = false;
      $(id).onclick = null;
    }
    $('friendManual').hidden = true;
    $('friendManual').value = '';
    for (const id of ['friendSteps','friendFields','friendReason','friendStatus']) $(id).replaceChildren();
  }
  $('friendClose').onclick = () => dialog.close();
  dialog.onclose = clearDialog;
  window.addEventListener('pagehide', () => {
    if (dialog.open) dialog.close();
    clearDialog();
  });

  async function copyPrivate(text, message, current) {
    $('friendManual').hidden = true;
    $('friendManual').value = '';
    try {
      await copyNow(text, dialog);
      if (current === session) $('friendStatus').textContent = message;
    } catch {
      if (current !== session) return;
      $('friendStatus').textContent = 'Choose Copy on the selected text, or press Ctrl+C (⌘C on Mac).';
      const box = $('friendManual');
      box.value = text;
      box.hidden = false;
      box.focus();
      box.select();
    }
  }

  function showSteps(steps) {
    for (const text of steps || []) {
      const li = document.createElement('li');
      li.textContent = text;
      $('friendSteps').append(li);
    }
  }

  async function runningRoom(game, id) {
    const data = await api(game === 'valheim' ? '/api/valheim' : '/api/dedicated');
    const room = data.rooms.find(r => r.id === id && (r.game || 'valheim') === game && r.status === 'running');
    if (!room) throw Error('This server is no longer available. Check Active servers or ask the host for a new invite.');
    return room;
  }

  async function joinServer(game, id, server, current) {
    const room = game === 'minecraft' ? server : await runningRoom(game, id);
    if (current !== session) return;
    const endpoint = game === 'zomboid' && /^(.+):(\d+)$/.exec(room.address || '');
    if (!room.address && !room.code) throw Error('The server is still getting ready. Wait a moment and choose How to join again.');
    $('friendReason').textContent = room.code ? 'Use the code in Valheim.' :
      'Use this address on the home network.' + (server.gameVersion ? ' Game version ' + server.gameVersion + '.' : '');
    const steps = {
      minecraft:['Open Minecraft Java and choose Multiplayer → Direct Connection.', 'Paste the address into Server Address and choose Join Server.'],
      valheim:['Open Valheim and choose Join Game → Add Server.', 'Enter the ' + (room.code ? 'join code' : 'address') + ' and join the server.'],
      palworld:['Open Palworld and choose Join Multiplayer Game.', 'Paste the address at the bottom and choose Connect.'],
      zomboid:['Open Multiplayer → Favorites → Add Server.', 'Enter the IP address and port below. ' +
        (room.password ? 'Fill in Server Password.' : 'Leave Server Password blank.'), 'Save the favorite and join with your in-game account.']
    };
    if (game === 'minecraft' && room.syncCode) {
      if (room.syncCode.startsWith('GH1.')) {
        steps.minecraft.unshift('For automatic setup, ask the host to choose Friends & chat → Invite to Minecraft. On your gaming PC, open Invitations → Accept & check pack. Review it and choose Install & join only if you trust it.',
          'For manual setup, paste the pack code into Game Harbor Pack Helper, then follow the steps below.');
      } else {
        steps.minecraft.unshift('Ask the host for the matching .mrpack file. Paste the pack code into Game Harbor Pack Helper, select the file and review the import.');
      }
    }
    showSteps(steps[game]);
    function field(label, value) {
      const row = document.createElement('div'), code = document.createElement('code'), button = document.createElement('button');
      code.textContent = value;
      button.className = 'nightButton primary';
      button.textContent = 'Copy ' + label;
      button.onclick = () => copyPrivate(value, 'Copied. Paste the ' + label + ' into your game.', current);
      row.append(code, button);
      $('friendFields').append(row);
    }
    if (endpoint) {
      field('IP address', endpoint[1]);
      field('port', endpoint[2]);
    } else if (room.code) field('join code', room.code);
    else field('address', room.address);
    if (game === 'minecraft' && room.syncCode) {
      const pack = document.createElement('button');
      pack.className = 'nightButton';
      pack.textContent = 'Copy code for manual setup';
      pack.onclick = () => copyPrivate(room.syncCode, 'Manual setup code copied for Game Harbor Pack Helper.', current);
      $('friendFields').append(pack);
    }
    if (room.password) {
      if (game !== 'zomboid') showSteps(['Enter the server password when asked.']);
      $('friendPassword').hidden = false;
      $('friendPassword').onclick = () => copyPrivate(room.password, 'Copied. Paste it into the server password box.', current);
    }
  }

  async function friendsAway(game, id, current) {
    const result = await api('/api/friend-link', {game,id});
    if (current !== session) return;
    $('friendReason').textContent = result.reason;
    if (!result.ready || !result.invite) {
      showSteps(result.steps);
      return;
    }
    const link = !!result.link;
    const instructions = ['Copy the invite and paste it into a private Discord message to your friend.'];
    if (link) {
      instructions.push((game === 'minecraft' ? 'Anyone with the link can see the server address.' :
        'Anyone with the link can see the game password.') + ' Keep it out of public channels.' +
        (result.expires ? ' The link expires ' + when(result.expires) + ' or when the server stops.' : ''));
      const revoke = $('friendRevoke');
      revoke.hidden = false;
      revoke.onclick = async () => {
        revoke.disabled = true;
        $('friendCopy').disabled = true;
        try {
          const reply = await api('/api/friend-link', {game,id,action:'revoke'});
          if (current !== session) return;
          if (!reply.revoked) throw Error(reply.reason || 'Couldn’t disable the link. Please try again.');
          clearDialog();
          $('friendReason').textContent = reply.reason || 'Link disabled. Anyone already in the game can keep playing.';
        } catch (error) {
          if (current !== session) return;
          revoke.disabled = false;
          $('friendCopy').disabled = false;
          $('friendStatus').textContent = error.message;
        }
      };
      if (result.expires) expiry = setTimeout(() => {
        if (current !== session) return;
        clearDialog();
        $('friendReason').textContent = 'This invite expired. Close this window and choose Friends away again for a new one.';
      }, Math.max(0,result.expires * 1000 - Date.now()));
    } else if (game === 'minecraft') {
      const preview = document.createElement('code');
      preview.textContent = result.gameAddress;
      const copy = document.createElement('button');
      copy.className = 'nightButton';
      copy.textContent = 'Copy address';
      copy.onclick = () => copyPrivate(result.gameAddress, 'Game address copied.', current);
      const row = document.createElement('div');
      row.append(preview, copy);
      $('friendFields').append(row);
      instructions.unshift('Use Minecraft Java ' + result.version + '. Keep your relay running.');
      instructions.push('Ask a friend on another network to confirm they can join. Harbor hasn’t tested the internet connection.');
    } else {
      // Read the password only from the signed-in user's current game, never from copied invite text.
      const room = await runningRoom(game, id);
      if (current !== session) return;
      if (room.password) {
        if (result.invite.includes(room.password)) throw Error('This invite contains the game password. Ask the host to check the server settings.');
        instructions.push('Then copy the game password and send it separately in the same private chat.');
        $('friendPassword').hidden = false;
        $('friendPassword').onclick = () => copyPrivate(room.password, 'Password copied. Send it separately in the private chat.', current);
      }
    }
    if (game === 'minecraft' && result.steps?.some(step => step.startsWith('GH1.'))) {
      instructions.unshift('For automatic pack setup, use Friends & chat → Invite to Minecraft instead. The Discord message below includes a code for manual setup.');
    }
    if (game === 'minecraft' && /^\/export\/[a-f0-9]{64}\.mrpack$/.test(result.packFile || '')) {
      const download = document.createElement('a');
      download.href = result.packFile;
      download.download = '';
      download.className = 'nightButton';
      download.textContent = 'Download pack to attach';
      $('friendFields').append(download);
      instructions.push('Attach the matching .mrpack file to your Discord message. The invite includes the pack code.');
    }
    showSteps(instructions);
    $('friendCopy').hidden = false;
    $('friendCopy').onclick = () => copyPrivate(result.invite, 'Copied. Open Discord and paste it into a private message.', current);
  }

  // Each list hands over its current record, so private values never become data attributes.
  window.harborShare = (button, game, room, id = room.id) => {
    if (room.status !== 'running') return false;
    if (button.hasAttribute('data-invite') && room.share) {
      quickCopy(button, room.share);
      return true;
    }
    const away = button.hasAttribute('data-away');
    if (!(away ? state?.owner : button.hasAttribute('data-join-server'))) return false;
    clearDialog();
    const current = session;
    $('friendHeading').textContent = away ? 'Invite friends away' : 'Join ' + gameName[game];
    $('friendWorld').textContent = [away && gameName[game], room.name || room.world_name].filter(Boolean).join(' · ');
    $('friendReason').textContent = away ? 'Checking whether friends can join…' : 'Checking the server…';
    dialog.showModal();
    const task = away ? friendsAway(game, id, current) : joinServer(game, id, room, current);
    task.catch(error => {
      if (current === session) $('friendReason').textContent = error.message;
    });
    return true;
  };

  joinFromLink();
})();
