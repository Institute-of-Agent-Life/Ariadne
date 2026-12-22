# Synthetic OLS. Residualize the requested term on the other regressors.
args <- commandArgs(trailingOnly=TRUE)
term <- args[1]
terms <- strsplit(args[2], ",")[[1]]
d <- read.csv(file("stdin"), stringsAsFactors=FALSE)
cat(as.character(getRversion()), "\n")
for (key in unique(d$fit)) {
    rows <- d[d$fit == key, ]
    others <- c("factor(app)", "factor(month)", setdiff(terms, term))
    model <- lm(reformulate(c(others, term), "y"), rows, na.action=na.fail)
    residual <- resid(lm(reformulate(others, term), rows))
    df <- df.residual(model)
    n <- nrow(rows)
    score <- residual * resid(model) / sum(residual^2)
    if (args[3] == "iid") {
        v <- sum(resid(model)^2) / df / sum(residual^2)
    } else if (args[3] == "hc1") {
        v <- sum(score^2) * n / df
    } else {
        g <- length(unique(rows$app))
        v <- sum(rowsum(score, rows$app)^2) * g/(g-1) * (n-1)/df
        df <- g-1
    }
    cat(key, sprintf("%.17g", c(coef(model)[term], sqrt(v), df, residual)), "\n")
}
