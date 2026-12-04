// `persisted: true` keeps the fake session under storageKey in localStorage the way auth-js does, so it survives a reload
// unless something removes that key.
// `refreshedToken` is what refreshSession hands out; empty means the refresh fails, as for a revoked session.
async function mockAccount(page, { signedIn = true, email, signOutFailures = 0, settingsError = '', resetFailures = 0, persisted = false, refreshedToken = '' } = {}) {
  await page.route("**/src/lib/supabase.ts*", (route) =>
    route.fulfill({
      contentType: "application/javascript",
      body: `
        const accountId=sessionStorage.getItem('kairo-test-account-id')||'fixture-account';
        const user={id:accountId,email:${email ? JSON.stringify(email) : "accountId+'@example.test'"}};
        const settingsError=${JSON.stringify(settingsError)};
        let signOutFailures=${signOutFailures};
        let resetFailures=${resetFailures};
        const persisted=${persisted};
        const refreshedToken=${JSON.stringify(refreshedToken)};
        const storageKey='sb-fixture-auth-token';
        if(persisted&&${signedIn}&&!sessionStorage.getItem('fixture-auth-seeded')){sessionStorage.setItem('fixture-auth-seeded','1');localStorage.setItem(storageKey,'1');}
        window.__resetRequests=[];
        let session=(persisted?localStorage.getItem(storageKey):${signedIn})?{user,access_token:'fixture-account-token'}:null;
        const callbacks=new Set();
        window.__changeAccount=signedIn=>{session=signedIn?{user,access_token:'fixture-account-token'}:null;if(persisted){if(session)localStorage.setItem(storageKey,'1');else localStorage.removeItem(storageKey);}for(const callback of callbacks)callback(session?'SIGNED_IN':'SIGNED_OUT',session)};
        window.__switchAccount=id=>{session={user:{id,email:id+'@example.test'},access_token:'fixture-'+id+'-token'};for(const callback of callbacks)callback('SIGNED_IN',session)};
        const query={select:()=>query,eq:()=>query,maybeSingle:async()=>settingsError==='read'?{data:null,error:{message:'fixture read failed'}}:{data:{use_trade_notes:false},error:null},upsert:async()=>({error:settingsError==='write'?{message:'fixture write failed'}:null}),then:resolve=>Promise.resolve({data:[],error:null}).then(resolve)};
        export const supabaseEnabled=true;
        export const supabase={auth:{storageKey,stopAutoRefresh:async()=>{window.__autoRefreshStopped=true},getSession:async()=>({data:{session}}),getUser:async()=>({data:{user:session?.user||null}}),refreshSession:async()=>{window.__refreshCalls=(window.__refreshCalls||0)+1;if(!session||!refreshedToken)return{data:{session:null},error:{message:'fixture refresh failed'}};session={...session,access_token:refreshedToken};return{data:{session},error:null}},onAuthStateChange:callback=>{callbacks.add(callback);return{data:{subscription:{unsubscribe:()=>callbacks.delete(callback)}}}},resetPasswordForEmail:async(email,options)=>{window.__resetRequests.push({email,redirectTo:options?.redirectTo});return resetFailures-->0?{error:{code:'over_email_send_rate_limit',message:'rate limited'}}:{error:null}},signOut:async(options)=>{(window.__signOutScopes||=[]).push(options?.scope||'global');if(signOutFailures-->0)return{error:new Error('fixture sign-out failed')};window.__changeAccount(false);return{error:null}}},from:()=>{window.__accountReads=(window.__accountReads||0)+1;return query}};
      `,
    }),
  );
}

module.exports = { mockAccount };
