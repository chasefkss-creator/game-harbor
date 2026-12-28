// Small, deterministic landscapes for the three game choices in the design study.
function landscape(canvas, scene) {
  const c = canvas.getContext('2d');
  const W = 440, H = 180;
  canvas.width = W * 2; canvas.height = H * 2; c.scale(2, 2);
  let seed = 450 + scene;
  const random = () => (seed = seed * 16807 % 2147483647) / 2147483647;
  const rect = (x,y,w,h,color) => { c.fillStyle = color; c.fillRect(x,y,w,h) };
  function poly(points,color) {
    c.fillStyle = color; c.beginPath();
    for(let i=0; i<points.length; i+=2)c.lineTo(points[i],points[i+1]);
    c.closePath(); c.fill()
  }
  function disk(x,y,r,color) {
    c.beginPath(); c.arc(x,y,r,0,Math.PI*2);c.fillStyle=color;c.fill();
  }
  function wash(colors,from=0,to=H){
    const g=c.createLinearGradient(0,from,0,to);
    colors.forEach((color,i)=>g.addColorStop(i/(colors.length-1),color));return g;
  }
  function halo(x,y,r,color) {
    const g=c.createRadialGradient(x,y,0,x,y,r);
    g.addColorStop(0,color); g.addColorStop(1,'transparent');disk(x,y,r,g);
  }
  function stars(count) {
    for(let i=0;i<count;i++){
      const x=random()*W,y=random()*100,d=random()*1.5+.45;
      rect(x,y,d,d,'#fff4dcaa');
      if(i%13===0){rect(x-2,y,5,1,'#fffce599');rect(x,y-2,1,5,'#fffce599')}
    }
  }
  function pine(x,y,h,color) {
    rect(x-h*.023,y-h,h*.046,h,color);
    for(let i=0;i<7;i++){
      const t=y-h+i*h*.105, w=(i+2)*.031*h;
      poly([x,t,x+w,t+h*.26,x+w*.5,t+h*.235,x+w*.42,t+h*.28,x,t+h*.24,x-w*.89,t+h*.285,x-w*.62,t+h*.23,x-w,t+h*.244],color)
    }
  }
  function hill(y,level,amp,color,block=false){
    let points=[0,H],v=0;
    for(let i=0;i<W+12;i+=block?8:3){
      v=v*.8+(random()-.48)*amp*.22;
      const top=y+Math.sin(i*.036+level)*amp*.67+Math.cos(i*.072)*amp*.21+v;
      if(block)points.push(i,Math.round(top/6)*6,i+8,Math.round(top/6)*6);
      else points.push(i,top);
    }
    poly(points.concat([W,H]),color);
  }
  if(scene===0){
    rect(0,0,W,H,wash(['#221357','#654bc7','#f897de','#ffa999','#491454']));
    halo(285,67,105,'#fa91ff'); rect(263,43,38,38,'#fff0cd'); stars(82);
    for(let i=0;i<28;i++) {
      let x=random()*435, y=10+random()*77;
      rect(x,y,random()*73,2,'#ffc0fe42');rect(x+7,y-4,random()*35,5,'#fab1fa23')
    }
    hill(95,0,28,'#995aa9',true);hill(115,1,24,'#603388',true);
    function block(x,y,w,h,front,top,side){
      const dx=Math.round(w*.43),dy=dx*.45;
      rect(x,y,w,h,front);
      poly([x,y,x+dx,y-dy,x+dx+w,y-dy,x+w,y],top);
      poly([x+w,y,x+dx+w,y-dy,x+dx+w,y+h-dy,x+w,y+h],side);
    }
    function tree(x,y,s) {
      block(x,y-19*s,7*s,19*s,'#392345','#483066','#25134c');
      block(x-11*s,y-31*s,24*s,17*s,'#3e4176','#fb9bb9','#232655');
      block(x-6*s,y-39*s,16*s,11*s,'#535392','#ef99d0','#342e72');
    }
    for(let x=140;x<450;x+=18) {
      let y=Math.round((130+Math.cos(x*.035)*7)/5)*5;
      block(x,y,18,66,'#392655','#b06391','#241b4c');
      if(random()<.55)tree(x,y,random()*.56+.4)
    }
    function tower(x,y,w,h){
      block(x,y,w,h,'#6953a1','#bfa5ff','#352968');
      rect(x,y,3,h,'#de96b1');
      for(let i=0;i<24;i++)rect(x+Math.floor(random()*(w-5)),y+random()*h,5,2,'#36214d49');
      block(x-2,y,w+4,4,'#493572','#efb3cc','#2b2558');
      for(let i=0;i<w;i+=7)block(x-2+i,y-6,4,6,'#7865ae','#efbbbf','#362660');
      for(let i=0;i<2;i++)rect(x+w*.32+8*i,y+12,3,6,'#ffcf77');
      rect(x+w+4,y+9,3,7,'#ffc678');
      rect(x+6,y-24,2,20,'#372755'); rect(x+8,y-24,12,6,'#fa6379');rect(x+17,y-22,9,6,'#e84488');
    }
    tower(341,51,20,55);tower(313,74,28,43);tower(369,70,18,40);
    block(339,87,30,25,'#58438a','#f6abc7','#2d2351');
    for(let i=0;i<4;i++)rect(342+7*i,85,4,4,'#a871a6');
    rect(347,99,10,17,'#26173a');rect(349,97,6,5,'#26173a');
    for(let x=288;x<425;x+=20){
      let y=x<308?123:x>390?112:109;
      block(x,y,21,80,'#4b2b60','#e894af','#2c2255');
      rect(x,y,21,5,'#935992');
      for(let i=0;i<20;i++)rect(x+Math.floor(random()*5)*4,y+4+Math.round(random()*16)*4,4,4,i%4?'#92548c5c':'#130d4144')
    }
    rect(328,110,9,63,wash(['#ffc5f7','#7dbdf7','#3d53c6'],115,172));rect(337,110,5,70,'#8174ea');
    tree(298,121,.94);tree(394,112,1.23);tree(250,141,.88);tree(427,123,2.4);
    block(370,143,58,40,'#241944','#a25da0','#1b1536');tree(390,141,.9);
    for(let i=0;i<28;i++)rect(310+random()*63,162+random()*16,random()*9+1,2,'#b790f6a1')
  }
  if(scene===1){
    rect(0,0,W,H,wash(['#05264b','#126ea8','#6ee9e4','#cdfdff','#7fbade']));
    stars(49);
    for(let i=0;i<315;i++){
      c.globalAlpha=Math.min(1,i/85,(315-i)/60);
      const x=125+i,y=38+Math.sin(x*.039)*13+Math.sin(x*.015)*25;
      rect(x,y-42,1,50,wash(['#04edd900','#4effda6e','#7dffc10a'],y-42,y+8))
    }
    c.globalAlpha=1;
    disk(301,59,23,'#edffff');halo(301,58,65,'#b1ffff9c');
    hill(83,0,32,'#4687bd');hill(91,2,27,'#2868a2');
    function peak(x,y,w,h){
      poly([x-w,y+h,x-w*.42,y+h*.45,x-w*.24,y+h*.35,x,y,x+w*.36,y+h*.42,x+w*.7,y+h*.59,x+w,y+h],'#397bb9');
      poly([x,y,x+w*.4,y+h*.44,x+w*.62,y+h*.51,x+w,y+h,x+w*.14,y+h*.7],'#19588e');
      poly([x-w*.58,y+h*.6,x-w*.3,y+h*.31,x-w*.24,y+h*.34,x,y,x+w*.42,y+h*.45,x+w*.26,y+h*.34,x+w*.23,y+h*.41,x,y+h*.12,x-w*.055,y+h*.29,x-w*.2,y+h*.44,x-w*.19,y+h*.36],'#b1ecff');
    }
    peak(232,22,88,96);peak(354,40,70,65);peak(396,18,90,108);
    hill(111,1,10,'#133e73');
    rect(0,117,W,63,wash(['#6fd8ef','#213a75'],117,180));
    for(let i=0;i<310;i++){
      const x=80+random()*380,y=118+random()*61;
      rect(x,y,random()*14+1,.5+random(),Math.abs(x-301)<random()*49?'#dcffffae':i%2?'#91f0fb73':'#0b2b5b66')
    }
    for(let i=0;i<54;i++){
      const x=150+random()*290;if(x<271||x>373)pine(x,118,random()*20+8,'#0c3559')
    }
    const ink='#121e3b';
    poly([278,126,303,131,335,131,367,123,352,138,293,139],ink);
    c.strokeStyle=ink;c.lineWidth=3;c.beginPath();c.moveTo(303,135);c.quadraticCurveTo(279,132,279,116);c.bezierCurveTo(279,104,291,116,283,116);c.moveTo(340,135);c.quadraticCurveTo(364,136,365,108);c.lineTo(373,110);c.stroke();
    rect(324,59,3,74,ink);poly([324,59,300,58,308,62,299,64,324,64],'#f1898c');
    poly([295,73,343,67,351,83,349,102,342,113,295,118,304,99,303,87],'#ffe4c5');
    for(let i=0;i<3;i++){
      const x=295+i*16,y=73-i*2;poly([x,y,x+8,y-1,x+15,y+13,x+16,y+28,x+8,y+44,x,y+45,x+8,y+28,x+7,y+14],'#b84a63')
    }
    for(let x=300;x<349;x+=9)disk(x,133,3,'#bc9772');
    for(let i=0;i<8;i++){pine(416+random()*32,154,44+random()*92,'#082648');pine(165+random()*70,148,35+random()*60,'#0d2e52')}
    hill(165,1,9,'#0a1832');
  }
  if(scene===2){
    rect(0,0,W,H,wash(['#613b80','#e45681','#ffaa69','#ffe997','#a64854']));
    halo(288,89,80,'#ffcb63');disk(288,89,32,'#fff6b3');
    for(let i=0;i<40;i++)rect(random()*W,random()*100,random()*70,random()*4,'#ffb97473');
    hill(101,1,21,'#ca6369');hill(111,2,21,'#a4435f');
    function oak(x,y,h,col,shade,light) {
      rect(x-6,y-h,12,h,col);rect(x-4,y-h,3,h,shade);
      for(const dir of [-1,1]){
        for(let i=0;i<7;i++)rect(x+dir*i*4-3,y-h*.54-i*4,8,13,col);
      }
      for(let i=0;i<37;i++){
        let dx=(random()-.5)*h*1.18,dy=Math.abs(dx)*.45+random()*h*.4,r=8+random()*h*.14;
        let ax=Math.round((x+dx-r)/3)*3,ay=Math.round((y-h+dy-r)/3)*3;
        rect(ax,ay,r*2,r*1.5,col);
        rect(ax,ay,r*1.7,r*.86,shade);
        rect(ax+3,ay-3,r*.8,4,light);
      }
    }
    oak(250,136,67,'#913758','#c04957','#ed8459');
    for(let x=170;x<452;x+=10){
      const y=132+Math.round(Math.cos(x*.028)*5/3)*3;
      rect(x,y,10,65,'#582346');rect(x,y,10,5,'#f68a43');
      rect(x,y+4,8,random()*9,'#b23543');
      for(let i=0;i<7;i++)rect(x+random()*6,y+6+random()*40,4,4,'#b33d4c80')
    }
    oak(389,133,114,'#5a1b45','#be3444','#ff8a34');
    rect(303,105,42,29,'#673142');
    for(let x=307;x<345;x+=5)rect(x,106,2,27,'#914437');
    for(let i=0;i<10;i++){rect(296+i*3,103-i*2,58-i*6,3,'#51233f');rect(296+i*3,103-i*2,4,3,'#ffbb53')}
    rect(329,113,8,13,'#ffd34c');rect(310,118,8,15,'#331838');rect(333,112,1,14,'#733238');
    halo(334,119,25,'#ffb53da6');rect(343,87,5,16,'#57233a');
    for(let i=0;i<44;i++){const x=190+random()*248;rect(x,123+random()*7,2,7,'#ed5d32')}
    for(let i=0;i<3;i++)oak(157+i*15,142,90+random()*53,'#481e40','#932143','#ef4940');
    hill(167,3,15,'#441535');stars(38);
  }
}
