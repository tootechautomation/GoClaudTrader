import json
exec(open('combo.py').read().split("span={")[0].replace("preds=np.mean([HistGradientBoostingRegressor","models=[HistGradientBoostingRegressor").replace(".fit(X[tr],np.clip(Y[tr],-2,3)).predict(X) for s in range(5)],0)",".fit(X[tr],np.clip(Y[tr],-2,3)) for s in range(5)]\npreds=np.mean([m.predict(X) for m in models],0)"))
trees=[]
for m in models:
    for it in m._predictors:
        nd=it[0].nodes
        trees.append([[int(n['feature_idx']),float(n['num_threshold']),int(n['left']),int(n['right']),int(n['missing_go_to_left']),int(n['is_leaf']),float(n['value'])] for n in nd])
base=float(np.mean([np.ravel(m._baseline_prediction)[0] for m in models]))
top=lambda q: float(np.quantile(preds[va],1-q))
json.dump({'base':base,'models':len(models),'alertCut':top(0.02),'recordCut':top(0.10),'trees':trees},open('../../edge/model.json','w'),separators=(',',':'))
print("cuts",top(0.02),top(0.10))
